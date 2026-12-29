package agents

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"calin/internal/proto"
	"calin/internal/text"
)

const toolTimeout = 60 * time.Second

type endpoint struct{ authority, path, address string }

func (e endpoint) Format(s fmt.State, _ rune) { io.WriteString(s, e.authority+"/<redacted>") }

func parseEndpoint(url string) (*endpoint, string) {
	const refused = "the tool endpoint is not a plain http:// URL on 127.0.0.1 or localhost with a port, and the mock calls nothing else"
	rest, ok := strings.CutPrefix(url, "http://")
	authority, path, slash := strings.Cut(rest, "/")
	host, port, colon := strings.Cut(authority, ":")
	if !ok || !slash || !colon || host != "127.0.0.1" && strings.ToLower(host) != "localhost" {
		return nil, refused
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return nil, refused
	}
	return &endpoint{authority, "/" + path, fmt.Sprintf("127.0.0.1:%d", n)}, ""
}

func (a *mockAgent) call(name, title string, args obj) bool {
	tool := &proto.ContentTool{Name: "mcp__calin__" + name, ToolKind: proto.ToolKindOther, Title: title, Input: raw(args)}
	if !a.start(tool) {
		return false
	}
	if a.mode != proto.PermissionModeAutonomous && !a.permit(tool, ToolAccess{Kind: Orchestrator}) {
		return false
	}
	a.rpcID++
	body := raw(obj{"jsonrpc": "2.0", "id": a.rpcID, "method": "tools/call", "params": obj{"name": name, "arguments": args}})
	ctx, cancel := context.WithTimeout(a.ctx, toolTimeout)
	defer cancel()
	var reply string
	var err error
	done := make(chan struct{})
	go func() { defer close(done); reply, err = a.endpoint.post(ctx, body) }()
	for !a.cut() {
		select {
		case <-done:
			if ctx.Err() == context.DeadlineExceeded {
				err = errors.New("the tool endpoint did not answer in time")
			}
			if err != nil {
				a.finishTool(proto.ItemStatusFailed, new(err.Error()))
				return false
			}
			a.chunk(reply)
			a.complete(proto.ItemStatusCompleted)
			return !a.cut()
		case <-a.ctx.Done():
		case <-a.Ready():
			a.input(a.Receive())
		}
	}
	cancel()
	<-done
	return false
}

func (e *endpoint) post(ctx context.Context, body []byte) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", "http://"+e.authority+e.path, bytes.NewReader(body))
	if err != nil {
		return "", errors.New("the tool call could not be written: invalid URI")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("User-Agent", "")
	transport := &http.Transport{DisableCompression: true, DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp4", e.address)
	}}
	response, err := transport.RoundTrip(req)
	if err != nil {
		if _, ok := errors.AsType[*net.OpError](err); ok {
			return "", fmt.Errorf("the tool endpoint is unreachable: %s", text.OSError(err))
		}
		return "", fmt.Errorf("the tool call failed in transit: %w", err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return "", fmt.Errorf("the tool endpoint's answer was cut short: %w", err)
	}
	v := parse(string(data))
	answer := object(v)
	if response.StatusCode != http.StatusOK {
		said := ""
		msg := answer["error"]
		if m := object(msg); m != nil {
			msg = m["message"]
		}
		if s, ok := msg.(string); ok {
			said = ": " + s
		}
		return "", fmt.Errorf("the tool endpoint answered HTTP %s%s", response.Status, said)
	}
	if v == nil && strings.TrimSpace(string(data)) != "null" {
		return "", errors.New("the tool endpoint's answer is not JSON")
	}
	if answer.has("error") {
		return "", errors.New(textOr(answer.child("error")["message"], "the tool call failed"))
	}
	result := answer.child("result")
	s := blockText(result["content"])
	if result["isError"] == true {
		return "", errors.New(s)
	}
	return s, nil
}
