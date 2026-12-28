package server

import (
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"calin/internal/agents"
	"calin/internal/auth"
	"calin/internal/core/manager"
	"calin/internal/core/store"
	"calin/internal/proto"
)

func toolNames(t *testing.T, list answer) []string {
	t.Helper()
	var names []string
	for _, item := range list.Result["tools"].([]any) {
		tool := item.(map[string]any)
		names = append(names, tool["name"].(string))
		equal(t, len(tool["description"].(string)) > 40, true)
		schema := tool["inputSchema"].(map[string]any)
		equal(t, schema["type"], any("object"))
		equal(t, schema["additionalProperties"], any(false))
	}
	return names
}

func TestToolHandshake(t *testing.T) {
	a := lead(t, managedOptions{app: func(c *Config) { c.Version = "1.2.3" }})

	// Clients probe for a newer protocol first, with a string id.
	probe := a.rpc(`"server-discover-probe-1"`, "server/discover", "{}")
	equal(t, probe.Error.Code, -32601)
	equal(t, probe.Error.Message, "method not found: server/discover")
	equal(t, probe.Result == nil, true)

	for asked, spoken := range map[string]string{
		`{"protocolVersion":"2025-11-25","capabilities":{"roots":{"listChanged":true}},"clientInfo":{"name":"claude-code","version":"2.1.332"}}`: "2025-11-25",
		`{"protocolVersion":"2025-06-18"}`: "2025-06-18",
		`{"protocolVersion":"2025-03-26"}`: "2025-03-26",
		`{"protocolVersion":"2024-11-05"}`: "2024-11-05",
		`{"protocolVersion":"2099-01-01"}`: "2025-11-25",
		`{"protocolVersion":7}`:            "2025-11-25",
		"null":                             "2025-11-25",
	} {
		hello := a.rpc("0", "initialize", asked).Result
		equal(t, hello["protocolVersion"], any(spoken))
		same(t, hello["serverInfo"], map[string]any{"name": "calin", "version": "1.2.3"})
		same(t, hello["capabilities"], map[string]any{"tools": map[string]any{}})
		wantStart(t, hello["instructions"].(string), "Calin's own tools for the agent of one session. Use attach_repo to work in a repository")
	}

	// A notification is acknowledged and never answered, and so is a response to a request the
	// server never made.
	for _, body := range []string{
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`, `{"jsonrpc":"2.0","method":"notifications/cancelled"}`,
		`{"jsonrpc":"2.0","method":"anything/else"}`, `{"jsonrpc":"2.0","id":null,"method":"ping"}`, `{"jsonrpc":"2.0","id":9,"result":{}}`,
	} {
		w := call(a, "POST", a.endpoint, body)
		status(t, w, 202)
		equal(t, w.Body.Len(), 0)
	}
	equal(t, call(a, "POST", a.endpoint, `{"jsonrpc":"2.0","id":2,"method":"ping"}`).Body.String(), `{"id":2,"jsonrpc":"2.0","result":{}}`)
	equal(t, call(a, "POST", a.endpoint, `{"id":"a","method":"x"}`).Body.String(), `{"error":{"code":-32601,"message":"method not found: x"},"id":"a","jsonrpc":"2.0"}`)

	same(t, toolNames(t, a.rpc("3", "tools/list", "null")), []string{
		"list_repos", "attach_repo", "link_pull_request", "dispatch", "cancel_child", "send_message", "report", "ask_user",
		"set_steps", "team_options", "decide_compaction", "name_task", "propose_repo_commands",
	})

	unknown := a.rpc("4", "resources/list", "null")
	equal(t, unknown.Error.Code, -32601)
	equal(t, unknown.Error.Message, "method not found: resources/list")
	for _, params := range []string{`{"name":"merge_branch"}`, `{"name":7}`, "null", "[]"} {
		noTool := a.rpc("5", "tools/call", params)
		equal(t, noTool.Error.Code, -32602)
		wantStart(t, noTool.Error.Message, "unknown tool: ")
	}

	for body, want := range map[string]string{
		`{"jsonrpc"`:          `{"error":{"code":-32700,"message":"the body is not JSON"},"id":null,"jsonrpc":"2.0"}`,
		"":                    `{"error":{"code":-32700,"message":"the body is not JSON"},"id":null,"jsonrpc":"2.0"}`,
		"[]":                  `{"error":{"code":-32600,"message":"expected one JSON-RPC message"},"id":null,"jsonrpc":"2.0"}`,
		"7":                   `{"error":{"code":-32600,"message":"expected one JSON-RPC message"},"id":null,"jsonrpc":"2.0"}`,
		"{}":                  `{"error":{"code":-32600,"message":"expected one JSON-RPC message"},"id":null,"jsonrpc":"2.0"}`,
		`{"method":["ping"]}`: `{"error":{"code":-32600,"message":"expected one JSON-RPC message"},"id":null,"jsonrpc":"2.0"}`,
	} {
		w := call(a, "POST", a.endpoint, body)
		status(t, w, 400)
		equal(t, w.Body.String(), want)
	}
	w := call(a, "POST", a.endpoint, strings.Repeat(" ", defaultBodyLimit+1))
	status(t, w, 413)
	equal(t, w.Body.String(), "Failed to buffer the request body: length limit exceeded")
	// The stream a client may ask for does not exist.
	w = call(a, "GET", a.endpoint, "")
	status(t, w, 405)
	equal(t, w.Header().Get("Allow"), "POST")
}

func TestToolsHaveHandlers(t *testing.T) {
	var offered []string
	for _, tool := range mcpOffer.tools {
		offered = append(offered, tool.name)
		if toolHandlers[tool.name] == nil {
			t.Errorf("%s cannot be called", tool.name)
		}
		if tool.name != "read_check_output" {
			continue
		}
		var schema struct {
			InputSchema struct {
				Properties struct {
					Limit struct{ Maximum int }
				}
			}
		}
		check(t, json.Unmarshal(tool.json, &schema, json.MatchCaseInsensitiveNames(true)))
		equal(t, schema.InputSchema.Properties.Limit.Maximum, manager.CheckOutputPage)
	}
	equal(t, len(offered), len(toolHandlers))
}

func TestAgentReposTools(t *testing.T) {
	a := lead(t, managedOptions{})
	equal(t, a.does("list_repos", "{}"), "Repositories Calin knows:\n"+
		"- api: attached to this session (write, primary) at "+a.params.Cwd+"\n"+
		"- docs: not attached; call attach_repo to work in it\n"+
		"- web: not attached; call attach_repo to work in it\n")
	// A client may leave the arguments out altogether.
	equal(t, a.rpc("1", "tools/call", `{"name":"list_repos"}`).Result["isError"], any(false))

	// The lead names its task, once.
	wantIn(t, a.does("name_task", `{"title":"Wire the web repo"}`), "has this title now")
	wantIn(t, a.does("name_task", `{"title":"Again"}`), "keeps the title")
	a.refused("name_task", `{"title":" "}`)

	text := a.does("attach_repo", `{"name":" web "}`)
	detail := a.detail()
	equal(t, detail.Session.Title, "Wire the web repo")
	web := detail.Repos[1]
	equal(t, web.Name, "web")
	equal(t, web.Mode, proto.RepoModeWrite)
	equal(t, text, "Attached web in write mode. Work in it at: "+web.Path+"\nIt is a git worktree on this session's branch ("+*web.Branch+"). Edit the repository only there, never in the user's own checkout.")
	fileText(t, web.Path, ".git")
	events := a.until(a.id, 0, func(e *proto.Event) bool {
		attached, ok := e.Body.(*proto.EventRepoAttached)
		return ok && attached.Repo.Name == "web"
	})
	equal(t, *events[len(events)-1].AgentID, a.params.AgentID)
	wantIn(t, a.does("list_repos", "{}"), "- web: attached to this session (write) at "+web.Path)

	docs := a.does("attach_repo", `{"name":"docs","mode":"read"}`)
	equal(t, docs, "Attached docs read-only. Read it at: "+a.detail().Repos[2].Path+"\nEdits there are refused: to edit it, call attach_repo again with mode write.")

	// Failures are results the model can act on, not transport errors.
	for _, refusal := range [][2]string{
		{`{"name":"nope"}`, "No repository is named nope. Call list_repos to see the names."},
		{`{"name":"web"}`, "web is already attached to this session, at"},
		{`{"name":"api","mode":"read"}`, "api is already attached"},
		{`{"name":"docs","mode":"read"}`, "docs is already attached"},
		{`{"name":"web","mode":"live"}`, "`mode` must be \"write\" or \"read\", not \"live\"."},
		{`{"name":"web","mode":{"b":1.0,"a":[2]}}`, "`mode` must be \"write\" or \"read\", not {\"a\":[2],\"b\":1.0}."},
		{`{"name":"  "}`, "attach_repo needs the repository's name in `name`."},
		{"{}", "attach_repo needs the repository's name in `name`."},
		{"null", "attach_repo needs the repository's name in `name`."},
	} {
		wantIn(t, a.refused("attach_repo", refusal[0]), refusal[1])
	}

	// A repo attached read-only can be attached again to be edited.
	text = a.does("attach_repo", `{"name":"docs","mode":"write"}`)
	var modes []string
	for _, repo := range a.detail().Repos {
		modes = append(modes, repo.Name+" "+string(repo.Mode))
	}
	same(t, modes, []string{"api write", "web write", "docs write"})
	wantIn(t, text, "Work in it at: "+a.detail().Repos[2].Path)
}

func TestRepoWithoutClone(t *testing.T) {
	p := play(t, managedOptions{})
	home := p.clone("home")
	put(t, home, ".calin/repos.yaml", "repos:\n  far: { url: git@github.com:you/far.git }\n")
	p.setHome(home)
	a := p.begin("work")
	wantIn(t, a.does("list_repos", "{}"), "- far: not cloned on this machine; the user has to clone it in Calin before it can be attached\n", "- home: not attached")
	wantIn(t, a.refused("attach_repo", `{"name":"far"}`), "far has no clone on this machine yet")
}

func TestNoRepos(t *testing.T) {
	a := play(t, managedOptions{}).begin("work")
	equal(t, a.does("list_repos", "{}"), "Calin knows no repository on this machine yet.")
}

func TestToolTokens(t *testing.T) {
	const ping = `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	a := lead(t, managedOptions{})
	near := a.endpoint[:len(a.endpoint)-1] + "0"
	if near == a.endpoint {
		near = a.endpoint[:len(a.endpoint)-1] + "1"
	}
	for _, path := range []string{apiRoot + "/mcp/nope", apiRoot + "/mcp/", near} {
		status(t, call(a, "POST", path, ping), 404)
	}
	status(t, call(a, "POST", a.endpoint, ping, "Origin", "https://example.com"), 403)
	status(t, call(a, "POST", a.endpoint, ping, "Host", "example.com"), 403)
	status(t, call(a, "POST", a.endpoint, ping), 200)

	// Another session's agent has another token, for its own session.
	other := a.begin("other")
	equal(t, other.endpoint != a.endpoint, true)
	other.does("name_task", `{"title":"Mine"}`)
	equal(t, a.get(other.id).Session.Title, "Mine")
	equal(t, a.detail().Session.Title, "work")

	// Once the agent has exited, its token opens nothing.
	a.emit(agents.TurnEnded{})
	a.reaches(a.id, proto.SessionStatusReview)
	status(t, call(a, "POST", a.endpoint, ping), 200)
	stopped := make(chan error, 1)
	go func() { stopped <- a.manager.Stop(t.Context(), a.id) }()
	equal(t, a.input(), agents.Input(agents.Stop{}))
	a.emit(agents.Exited{})
	check(t, <-stopped)
	eventually(t, "the token still opens the endpoint", func() bool { return call(a, "POST", a.endpoint, ping).Code == 404 })
}

// In both modes the endpoint answers to this machine only, and another caller learns nothing: it
// gets the answer an unknown token gets.
func TestToolEndpointIsLocal(t *testing.T) {
	const ping = `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	const private = "127.0.0.2:4680"
	for name, env := range map[string]environment{"local": nil, "public": publicEnv(), "private": {auth.EnvPrivateURLs: "http://" + private}} {
		t.Run(name, func(t *testing.T) {
			p := play(t, managedOptions{app: func(c *Config) { c.Lookup = env.lookup }})
			a := p.begin("work")
			ask := func(path, peer string, headers ...string) (int, string, http.Header) {
				r := httptest.NewRequest("POST", path, strings.NewReader(ping))
				r.Host, r.RemoteAddr = local, peer
				for i := 0; i < len(headers); i += 2 {
					if headers[i] == "Host" {
						r.Host = headers[i+1]
						continue
					}
					r.Header.Set(headers[i], headers[i+1])
				}
				w := httptest.NewRecorder()
				a.ServeHTTP(w, r)
				return w.Code, w.Body.String(), w.Header()
			}
			for _, peer := range []string{"127.0.0.1:9", "127.0.0.9:9", "[::1]:9", "[::ffff:127.0.0.1]:9"} {
				code, _, _ := ask(a.endpoint, peer)
				equal(t, code, 200)
			}
			hidden := func(peer string, headers ...string) {
				t.Helper()
				code, body, header := ask(a.endpoint, peer, headers...)
				equal(t, code, 404)
				equal(t, body, `{"error":"unknown tool endpoint"}`)
				_, _, unknown := ask(apiRoot+"/mcp/nope", peer, headers...)
				same(t, header, unknown)
			}
			for _, peer := range []string{"100.64.0.2:9", "192.0.2.1:9", "[fe80::1]:9", ""} {
				hidden(peer)
			}
			if a.private == nil {
				for _, forward := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-IP"} {
					for _, value := range []string{"127.0.0.1", "", "for=127.0.0.1;proto=http"} {
						hidden("127.0.0.1:9", forward, value)
					}
				}
			} else {
				key := pair(t, a.App, private, issueCode(t, a.App, p.browser))
				hidden("127.0.0.1:9", key...)
			}
			if a.public != nil {
				hidden("127.0.0.1:9", "Host", public)
				cookie := session(t, a.App, "alice@example.com")
				hidden("127.0.0.1:9", "Host", public, "X-Forwarded-For", "203.0.113.7", "Cookie", cookie, "Origin", site)
				// The token does not open the rest of the API.
				token := a.endpoint[strings.LastIndexByte(a.endpoint, '/')+1:]
				for _, credential := range [][]string{{"Authorization", "Bearer " + token}, {"Cookie", auth.SessionCookie + "=" + token}} {
					status(t, call(a, "GET", apiRoot+"/sessions", "", credential...), 401)
				}
			}
		})
	}
}

// Whatever the mode, agents are given the loopback address the server was bound to.
func TestBoundToolEndpoint(t *testing.T) {
	for name, env := range map[string]environment{"local": nil, "public": publicEnv(), "private": privateEnv()} {
		t.Run(name, func(t *testing.T) {
			p := play(t, managedOptions{app: func(c *Config) { c.Lookup = env.lookup }})
			if p.private != nil {
				// An address of no interface: only loopback serves.
				p.listeners[0].addr = netip.MustParseAddrPort("192.0.2.1:0")
			}
			address, _ := startServer(t, p.App)
			a := p.begin("work")
			wantStart(t, *a.params.ToolEndpoint, "http://"+address+apiRoot+"/mcp/")
			post := func(url, body string) (int, string) {
				t.Helper()
				answer, err := http.Post(url, "application/json", strings.NewReader(body))
				check(t, err)
				defer answer.Body.Close()
				text, err := io.ReadAll(answer.Body)
				check(t, err)
				return answer.StatusCode, string(text)
			}
			code, body := post(*a.params.ToolEndpoint, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
			equal(t, code, 200)
			wantIn(t, body, "attach_repo")
			code, _ = post("http://"+address+apiRoot+"/mcp/0000", `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
			equal(t, code, 404)
		})
	}
}

func (a *agent) appendLink(link proto.WorkLink) {
	a.t.Helper()
	_, err := a.manager.Store().Append(a.t.Context(), link.SessionID, store.EventDraft{Body: &proto.EventWorkLinked{Link: link}})
	check(a.t, err)
}

func TestLinkedPullRequest(t *testing.T) {
	a := lead(t, managedOptions{})
	other := a.begin("other")
	link := proto.WorkLink{
		SessionID: a.id, RepoID: a.repo("web").ID, Kind: proto.WorkKindPullRequest, Number: 5,
		URL: "https://github.com/acme/web/pull/5", Title: "Test CI", Origin: proto.LinkOriginOpened, LinkedAt: 1,
	}
	a.appendLink(link)
	equal(t, a.does("link_pull_request", `{"repo":"web","number":5}`), "Linked "+link.URL+" to this session.")
	a.refused("link_pull_request", fmt.Sprintf(`{"repo":"web","number":5,"session_id":%q}`, other.id))
	equal(t, len(a.get(other.id).Links), 0)
	same(t, a.detail().Links, []proto.WorkLink{link})
}

func TestRefusedPullRequests(t *testing.T) {
	a := lead(t, managedOptions{})
	const wrong = "link_pull_request needs only `url` or both `repo` and a positive integer `number`."
	const url = `"url":"https://github.com/acme/web/pull/5"`
	for _, refusal := range [][2]string{
		{`{}`, wrong},
		{`null`, wrong},
		{`{"number":5}`, wrong},
		{`{"repo":"web"}`, wrong},
		{`{"repo":"web","number":0}`, wrong},
		{`{"repo":"web","number":-1}`, wrong},
		{`{"repo":"web","number":1.5}`, wrong},
		{`{"repo":"web","number":4294967296}`, wrong},
		{`{"repo":"web","number":"5"}`, wrong},
		{`{` + url + `,"repo":"api","number":5}`, wrong},
		{`{` + url + `,"session_id":"other"}`, wrong},
		{`{"url":""}`, "pull request URL"},
		{`{"url":"https://github.com/acme/web/issues/5"}`, "pull request URL"},
		{`{"url":"https://elsewhere.test/acme/web/pull/5"}`, "pull request URL"},
		{`{` + url + `}`, "acme/web"},
		{`{"repo":"missing","number":5}`, "missing"},
		{`{"repo":"web","number":5}`, "GitHub"},
	} {
		wantIn(t, a.refused("link_pull_request", refusal[0]), refusal[1])
	}
	equal(t, len(a.detail().Links), 0)
}

func TestManualTodos(t *testing.T) {
	a := lead(t, managedOptions{})
	const steps = `{"steps":[{"title":"Test","state":"needs_user","todos":[
		{"kind":"manual","id":"a","text":"Try it","blocking":true},
		{"kind":"manual","id":"b","text":"Verify","blocking":true},
		{"kind":"agent","id":"c","text":"Run tests","done":false}]}]}`
	equal(t, a.does("set_steps", steps), "Recorded 1 steps. The user sees them now.")
	tick := func(id string, done bool) error {
		return a.manager.SetTodo(t.Context(), a.id, proto.SetTodoRequest{Step: "Test", ID: id, Done: done})
	}
	for _, id := range []string{"c", "missing"} {
		equal(t, coreFailure(tick(id, true)).code, 409)
	}
	ticked := make(chan error, 1)
	go func() { ticked <- tick("a", true) }()
	a.does("set_steps", steps)
	check(t, <-ticked)
	a.does("set_steps", steps)
	done := func() []bool {
		step := a.detail().Steps[0]
		equal(t, step.State, proto.StepStateNeedsUser)
		return []bool{step.Todos[0].(*proto.TaskTodoManual).Done, step.Todos[1].(*proto.TaskTodoManual).Done}
	}
	same(t, done(), []bool{true, false})
	check(t, tick("a", false))
	same(t, done(), []bool{false, false})

	const wrong = "set_steps needs `steps`: a list of objects"
	for _, args := range []string{
		"{}", "null", `{"steps":null}`, `{"steps":{}}`, `{"steps":[{"title":"x"}]}`, `{"steps":[{"title":"x","state":"over"}]}`,
		strings.Replace(steps, `"blocking":true`, `"blocking":true,"done":true`, 1),
	} {
		wantStart(t, a.refused("set_steps", args), wrong)
	}
	a.refused("set_steps", strings.Replace(steps, `"id":"b"`, `"id":"a"`, 1))
}

func TestProposedCommands(t *testing.T) {
	a := lead(t, managedOptions{})
	home := a.clone("home")
	const yaml = "repos:\n  # The API.\n  api:\n    setup: \"echo first\"\n"
	put(t, home, ".calin/repos.yaml", yaml)
	a.setHome(home)

	const wrong = "`checks` must be a list of strings."
	for _, refusal := range [][2]string{
		{`{"reason":"r"}`, "propose_repo_commands needs `repo`: a string that is not blank."},
		{`{"repo":"api"}`, "propose_repo_commands needs `reason`: a string that is not blank."},
		{`{"repo":"api","reason":"r"}`, "propose at least one of"},
		{`{"repo":"api","reason":"r","clean":["x"]}`, "`clean` must be a string."},
		{`{"repo":"api","reason":"r","setup":1}`, "`setup` must be a string."},
		{`{"repo":"api","reason":"r","checks":"make"}`, wrong},
		{`{"repo":"api","reason":"r","checks":[1]}`, wrong},
	} {
		wantIn(t, a.refused("propose_repo_commands", refusal[0]), refusal[1])
	}
	equal(t, a.does("propose_repo_commands", `{"repo":"api","clean":"rm -rf target","checks":["make check"],"setup":null,"reason":"cargo builds there"}`),
		"Proposed. Nothing changed yet: the user reviews it in Calin's Settings → Projects and accepts or rejects it. Carry on with the work; do not edit api's entry in repos.yaml yourself.")
	proposals, err := a.manager.RepoProposals()
	check(t, err)
	equal(t, len(proposals), 2)
	equal(t, proposals[0].Key, proto.RepoCommandKeyChecks)
	same(t, proposals[1].Value, []string{"rm -rf target"})

	// No tool accepts it.
	noTool := a.rpc("9", "tools/call", fmt.Sprintf(`{"name":"accept_repo_proposal","arguments":{"id":%q}}`, proposals[0].ID))
	equal(t, noTool.Error.Code, -32602)
	equal(t, fileText(t, filepath.Join(home, ".calin/repos.yaml")), yaml)

	// The agent's own token opens no other route.
	a.needs("POST", "/repo-proposals/{id}/accept")
	accept := apiRoot + "/repo-proposals/" + proposals[1].ID + "/accept"
	token := a.endpoint[strings.LastIndexByte(a.endpoint, '/')+1:]
	for _, headers := range [][]string{nil, {"Authorization", "Bearer " + token}, {"Origin", "http://" + local}} {
		if w := call(a, "POST", accept, "", headers...); w.Code != 401 && w.Code != 403 {
			t.Fatalf("%v: %d", headers, w.Code)
		}
	}
	equal(t, fileText(t, filepath.Join(home, ".calin/repos.yaml")), yaml)
	saved := read[proto.RepoCommandsSaved](t, a.call("POST", "/repo-proposals/"+proposals[1].ID+"/accept", ""), 200)
	at := slices.IndexFunc(saved.Repos, func(repo proto.Repo) bool { return repo.Name == "api" })
	equal(t, *saved.Repos[at].Clean, "rm -rf target")
	equal(t, saved.Status.ReposFileUncommitted, true)
	wantStart(t, fileText(t, filepath.Join(home, ".calin/repos.yaml")), "repos:\n  # The API.\n  api:\n")
}
