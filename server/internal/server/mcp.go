package server

import (
	"context"
	_ "embed"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"slices"

	"calin/internal/core"
	"calin/internal/proto"
	"calin/internal/secret"
)

// JSON-RPC 2.0, section 5.1.
const (
	parseError     = -32700
	invalidRequest = -32600
	methodNotFound = -32601
	invalidParams  = -32602
)

// mcpVersions are the revisions of the Model Context Protocol this endpoint speaks, newest first.
var mcpVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

// The names in mcp_tools.json are sorted, as the Rust server sends them.
//
//go:embed mcp_tools.json
var mcpText []byte

var mcpOffer = readOffer(mcpText)

type offer struct {
	instructions string
	tools        []offeredTool
}

type offeredTool struct {
	name string
	json jsontext.Value
}

func readOffer(data []byte) offer {
	var read struct {
		Instructions string           `json:"instructions"`
		Tools        []jsontext.Value `json:"tools"`
	}
	if err := json.Unmarshal(data, &read); err != nil {
		panic(err)
	}
	out := offer{instructions: read.Instructions}
	for _, definition := range read.Tools {
		var named struct {
			Name string `json:"name"`
		}
		if err := errors.Join(json.Unmarshal(definition, &named), definition.Compact()); err != nil {
			panic(err)
		}
		out.tools = append(out.tools, offeredTool{named.Name, definition})
	}
	return out
}

type rpcReply struct {
	Error   *rpcError      `json:"error,omitempty"`
	ID      jsontext.Value `json:"id"`
	JSONRPC string         `json:"jsonrpc"`
	Result  any            `json:"result,omitzero"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (reply rpcReply) response(code int) response {
	reply.JSONRPC = "2.0"
	data, err := json.Marshal(reply, jsontext.AllowInvalidUTF8(true))
	return encodedResponse(code, data, err)
}

func notRPC(code int, message string) response {
	return rpcReply{ID: jsontext.Value("null"), Error: &rpcError{code, message}}.response(http.StatusBadRequest)
}

// callTool answers one JSON-RPC message of the agent whose token is in the path. A token that
// opens nothing gets the answer that authorize gives to a caller from elsewhere.
func (r *request) callTool() response {
	if r.app.manager == nil {
		return noToolEndpoint()
	}
	agent, live := r.app.manager.AgentForToken(secret.New(r.PathValue("token")))
	if !live {
		return noToolEndpoint()
	}
	body, bad := readBody(r.Request, plain)
	if bad.code != 0 {
		return bad
	}
	message, err := proto.Canonical(body)
	if err != nil {
		return notRPC(parseError, "the body is not JSON")
	}
	fields := fieldsOf(message)
	method, isCall := fields.text("method")
	id, hasID := fields["id"]
	switch {
	case !isCall && !hasID:
		return notRPC(invalidRequest, "expected one JSON-RPC message")
	case !isCall || !hasID || id.Kind() == 'n':
		return response{code: http.StatusAccepted}
	}
	call := toolCall{app: r.app, agent: agent, args: fieldsOf(fields["params"])}
	// An agent that leaves must not stop a tool halfway.
	result, refusal := call.method(context.WithoutCancel(r.Context()), method)
	return rpcReply{ID: id, Result: result, Error: refusal}.response(http.StatusOK)
}

func noToolEndpoint() response { return failure(http.StatusNotFound, "unknown tool endpoint") }

// fields are the members of a JSON object, none when it is another value.
type fields map[string]jsontext.Value

func fieldsOf(value jsontext.Value) fields {
	if value.Kind() != '{' {
		return nil
	}
	var members fields
	if err := json.Unmarshal(value, &members); err != nil {
		return nil
	}
	return members
}

func (f fields) text(key string) (string, bool) { return textOf(f[key]) }

func textOf(value jsontext.Value) (string, bool) {
	if value.Kind() != '"' {
		return "", false
	}
	text, err := jsontext.AppendUnquote(nil, value)
	return string(text), err == nil
}

func itemsOf(value jsontext.Value) ([]jsontext.Value, error) {
	if value.Kind() != '[' {
		return nil, errors.New("not a list")
	}
	var items []jsontext.Value
	err := json.Unmarshal(value, &items)
	return items, err
}

// absent is true for a member that is missing or null.
func (f fields) absent(key string) bool { return len(f[key]) == 0 || f[key].Kind() == 'n' }

// toolCall is a request of an agent with its params or, once a tool is known, the tool's arguments.
type toolCall struct {
	app   *App
	agent core.AgentRef
	args  fields
}

type toolList struct {
	Tools []jsontext.Value `json:"tools"`
}

type handshake struct {
	Capabilities struct {
		Tools struct{} `json:"tools"`
	} `json:"capabilities"`
	Instructions    string `json:"instructions"`
	ProtocolVersion string `json:"protocolVersion"`
	ServerInfo      struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"serverInfo"`
}

func (c toolCall) method(ctx context.Context, name string) (any, *rpcError) {
	switch name {
	case "initialize":
		return c.initialize(), nil
	case "ping":
		return struct{}{}, nil
	case "tools/list":
		return c.tools(ctx), nil
	case "tools/call":
		return c.run(ctx)
	}
	return nil, &rpcError{methodNotFound, "method not found: " + name}
}

func (c toolCall) initialize() handshake {
	hello := handshake{Instructions: mcpOffer.instructions, ProtocolVersion: mcpVersions[0]}
	if wanted, _ := c.args.text("protocolVersion"); slices.Contains(mcpVersions, wanted) {
		hello.ProtocolVersion = wanted
	}
	hello.ServerInfo.Name, hello.ServerInfo.Version = "calin", c.app.version
	return hello
}

func (c toolCall) tools(ctx context.Context) toolList {
	hidden := map[string]bool{
		"decide_compaction": !c.app.manager.IsRootPlanner(c.agent),
		"read_check_output": !c.app.manager.CheckOutputEnabled(ctx, c.agent),
	}
	var list toolList
	for _, tool := range mcpOffer.tools {
		if !hidden[tool.name] {
			list.Tools = append(list.Tools, tool.json)
		}
	}
	return list
}

type toolResult struct {
	Content []toolText `json:"content"`
	IsError bool       `json:"isError"`
}

type toolText struct {
	Text string `json:"text"`
	Type string `json:"type"`
}

// toolError is what a tool that could not do what was asked tells the model.
type toolError string

func (e toolError) Error() string { return string(e) }

// run runs a tool. One that cannot do what was asked still answers, with isError and words the
// model can act on: only a call that names no tool of this server is a protocol error.
func (c toolCall) run(ctx context.Context) (any, *rpcError) {
	name, _ := c.args.text("name")
	run, known := toolHandlers[name]
	if !known || name == "read_check_output" && !c.app.manager.CheckOutputEnabled(ctx, c.agent) {
		return nil, &rpcError{invalidParams, "unknown tool: " + name}
	}
	c.args = fieldsOf(c.args["arguments"])
	text, err := run(c, ctx)
	if err != nil {
		return toolResult{Content: []toolText{{failureText(name, err), "text"}}, IsError: true}, nil
	}
	for _, note := range c.app.manager.TakeCompactionSuggestions(c.agent) {
		text += "\n\n" + note
	}
	return toolResult{Content: []toolText{{text, "text"}}}, nil
}

func failureText(tool string, err error) string {
	if said, ok := errors.AsType[toolError](err); ok {
		return string(said)
	}
	if refusal, ok := errors.AsType[*core.Error](err); ok && refusal.IsRefusal() {
		return refusal.Error()
	}
	slog.Error("a tool call failed", "tool", tool, "error", err)
	return "Calin could not do this because of an internal error. Tell the user."
}
