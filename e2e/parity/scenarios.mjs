import { appendFileSync, mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { repo, until } from "./server.mjs";

const workflow = `version: 1
name: Try
nodes:
  - { id: start, type: start }
  - { id: work, type: agent, prompt: "{{task}}" }
  - { id: ok, type: end }
edges:
  - { from: start, to: work }
  - { from: work.done, to: ok }
`;

async function confirmed(s, method, path, action, body) {
  const { token } = await s.post("/confirmations", action);
  return s.api(method, path, body, { "x-calin-confirm": token });
}

async function setup(s) {
  const path = join(s.root, "home");
  const folder = join(s.root, "code");
  const alpha = repo(s, "alpha");
  const beta = repo(s, "beta");
  mkdirSync(join(s.root, ".claude/agents"), { recursive: true });
  writeFileSync(join(s.root, ".claude/agents/checker.md"), "---\nname: checker\ndescription: Check.\n---\nBody\n");
  await s.get("/folders?path=" + folder);
  await s.post("/home/preview", { path });
  await s.post("/home/init", { path });
  await s.post("/home/scan", { path: folder });
  await s.post("/home/repos", { folder, paths: [alpha] });
  const upstream = repo(s, "sample", join(s.root, "upstream"));
  appendFileSync(join(path, ".calin/repos.yaml"), '  sample: { url: "file://' + upstream + '" }\n');
  await s.get("/home/status");
  await confirmed(s, "POST", "/home/commit", { action: "commit_home_repos" }, {});
  await s.get("/home/pull");
  await s.call("POST", "/api/v1/home/pull");
  await s.api("PUT", "/settings", { home_repo: path, scan_roots: [folder], clone_root: folder, github_project: "acme/1" });
  await s.get("/settings");
  const second = await s.post("/repos", { path: beta });
  await s.post("/repos/refresh");
  const registry = await s.get("/repos");
  const first = registry.find(r => r.name === "alpha");
  const sample = registry.find(r => r.name === "sample");
  await s.post("/repos/" + sample.id + "/clone");
  await until("clone", async () => (await s.poll("/repos")).some(r => r.id === sample.id && r.available));
  const branches = "/repos/" + sample.id;
  await s.get(branches + "/branches");
  await s.api("PUT", branches + "/default-branch", { branch: "main" });
  await s.post(branches + "/default-branch/refresh");
  await s.get("/repos");
  await s.api("PUT", "/repos/" + first.id + "/commands", { checks: ["true"], setup: "true" });
  await s.call("POST", "/api/v1/repos/" + first.id + "/clone");
  await s.get("/repo-sets");
  const proposals = ["checks", "clean"].map(key => ({
    id: key, key, repo_name: first.name, repo_id: first.id, value: ["true"],
    session_id: "fixture", reason: "test", proposed_at: 1700000000000,
  }));
  writeFileSync(join(s.data, "repo_proposals.json"), JSON.stringify({ proposals }));
  await s.get("/repo-proposals");
  await s.post("/repo-proposals/checks/accept");
  await s.api("DELETE", "/repo-proposals/clean");
  await s.get("/catalog");
  await s.call("GET", "/api/v1/catalog/file?kind=agent&name=checker&source=user");
  await s.post("/workflows/check", { yaml: workflow });
  await confirmed(s, "PUT", "/workflows/try", { action: "save_workflow", workflow_id: "try", commit: true }, { yaml: workflow, commit: true });
  await s.get("/workflows");
  await s.get("/workflows/try/source");
  return [first.id, second.id];
}

async function start(s, prompt, options) {
  const { session } = await s.post("/sessions", { prompt, permission_mode: "autonomous", ...options });
  return "/sessions/" + session.id;
}

async function wait(s, path, status = "review") {
  await until(path + " " + status, async () => (await s.poll(path))?.session?.status === status);
  return s.get(path);
}

async function events(s, path, after_seq = 0) {
  const topic = "session:" + path.split("/")[2];
  return s.ws("/ws", [JSON.stringify({ op: "subscribe", topic, after_seq })], "subscribed");
}

async function tasks(s) {
  const path = await start(s, "Permissions", { permission_mode: "ask" });
  let seq = 0;
  await wait(s, path, "waiting");
  for (const decision of ["allow", "deny"]) {
    const frames = await events(s, path, seq);
    const pending = frames.find(m => m.event?.body.type === "permission_requested");
    if (!pending) throw new Error("Missing permission request");
    seq = pending.event.seq;
    await s.post(path + "/permissions/" + pending.event.body.request.id, { decision });
    if (decision === "allow") await until("second permission", async () =>
      (await s.poll(path + "/conversation")).events.filter(e => e.body.type === "permission_requested").length === 2);
  }
  await wait(s, path);
  await events(s, path);
  for (const suffix of ["conversation", "timeline", "graph", "team"]) await s.get(path + "/" + suffix);
  await s.get("/usage" + path);
  await s.api("PUT", path + "/model", { model: "mock-2" });
  await s.api("PUT", path + "/effort", { effort: "high" });
  await s.api("PUT", path + "/auto-resume", { enabled: false });
  await s.api("PUT", path + "/advisor", { enabled: true });
  const topic = "session:" + path.split("/")[2];
  const after_seq = (await s.get(path)).session.head_seq;
  const renamed = message => message.event?.body.type === "session_renamed";
  const ready = Promise.withResolvers();
  const live = s.ws("/ws", [JSON.stringify({ op: "subscribe", topic, after_seq })], renamed, message => {
    if (message.op === "subscribed") ready.resolve();
  });
  await Promise.all([live, ready.promise.then(() => s.api("PUT", path + "/title", { title: "Renamed" }))]);
  for (const op of ["pin", "unpin", "archive", "unarchive"]) await s.post(path + "/" + op);
  const ask = await start(s, "Choose demo: ask", { permission_mode: "ask" });
  await until("question turn complete", async () => {
    const detail = await s.poll(ask);
    return detail.session.status === "waiting" && detail.agents[0]?.status === "idle";
  });
  await wait(s, ask, "waiting");
  const question = (await s.get(ask + "/conversation")).events.find(e => e.body.type === "question_asked").body.question;
  await s.post(ask + "/questions/" + question.id, { answer: question.options[0] });
  await wait(s, ask);
  await events(s, ask);
  const todo = await start(s, "Export demo: checklist");
  await wait(s, todo);
  await s.api("PUT", todo + "/todo", { step: "Verify export", id: "open", done: true });
  const flow = await start(s, "Check workflow", { workflow: "try" });
  await wait(s, flow);
  await s.get(flow + "/workflow");
}

export async function scenarios(s) {
  await s.get("/me");
  await s.get("/runners");
  await s.get("/roles/defaults");
  await s.get("/roles/planner/prompt");
  await s.get("/usage");
  await s.get("/usage/limits");
  await s.get("/system/memory");
  await s.get("/sessions");
  await edges(s);
  await account(s);
  const repos = await setup(s);
  await tasks(s);
  await files(s, repos);
  await github(s, repos[0]);
  await automation(s);
  await terminals(s);
  await dispatch(s);
  await lifecycle(s);
  await s.call("POST", "/auth/logout");
}

async function files(s, [repo_id, other]) {
  const upload = () => s.api("POST", "/attachments?name=note.txt", Buffer.from("sample"), { "content-type": "text/plain" });
  const unused = await upload();
  await confirmed(s, "DELETE", "/attachments/" + unused.id, { action: "forget_attachment", attachment_id: unused.id });
  const attachment = await upload();
  const path = await start(s, "Edit", { repos: [{ repo_id, mode: "write" }], attachments: [attachment.id] });
  const { session, repos } = await wait(s, path);
  const session_id = session.id;
  const session_repo_id = repos[0].id;
  const work = path + "/repos/" + session_repo_id;
  const file = work + "/file?path=README.md";
  await s.get(path + "/changes");
  await s.get(work + "/tree");
  await s.get(work + "/branches");
  await s.get(work + "/diff?path=calin-mock-notes.md");
  const { hash } = await s.get(file);
  await s.api("PUT", file, { text: "# Modified\n", expected_hash: hash });
  await s.call("PUT", "/api/v1" + file, { text: "stale", expected_hash: hash });
  await s.post(work + "/setup");
  const note = path + "/attachments/" + attachment.id;
  await s.get(note);
  await confirmed(s, "DELETE", note, { action: "delete_attachment", session_id, attachment_id: attachment.id });
  const artifacts = join(s.data, "sessions", session_id, "work/artifacts");
  mkdirSync(artifacts, { recursive: true });
  writeFileSync(join(artifacts, "report.html"), "<h1>Report</h1>");
  await s.get(path + "/artifacts");
  await s.get(path + "/artifacts/file?path=artifacts/report.html");
  await s.post(path + "/repos", { repo_id: other, mode: "read" });
  await s.post(path + "/links", { repo_id, kind: "issue", number: 4 });
  await s.get("/links?session=" + session_id);
  await s.api("DELETE", path + "/links?repo_id=" + repo_id + "&kind=issue&number=4");
  await s.get("/worktrees");
  const remove = { worktrees: [{ session_id, session_repo_id }], discard_unsaved: true, delete_attachments: false };
  await confirmed(s, "POST", "/worktrees/remove", { action: "remove_worktrees", ...remove }, remove);
  await s.post(work + "/worktree");
  await s.post(path + "/archive");
  const plan = await s.get("/worktrees/cleanup?task=" + session_id);
  const items = plan.items.map(({ session_id, session_repo_id, branch, worktree, local_tip }) =>
    ({ session_id, session_repo_id, branch, worktree, local_tip }));
  const cleanup = { scope: { scope: "task", session_id }, items, discard_unsaved: false };
  await confirmed(s, "POST", "/worktrees/cleanup", { action: "clean_up", ...cleanup }, cleanup);
  const shipping = await start(s, "Ship", { repos: [{ repo_id, mode: "write" }] });
  await wait(s, shipping);
  await s.post(shipping + "/ship", {});
  await wait(s, shipping, "shipping");
  await s.get(shipping + "/pull-requests");
  await s.post(shipping + "/pull-requests/refresh");
  const spare = await s.post("/repos", { path: repo(s, "spare") });
  await s.api("DELETE", "/repos/" + spare.id);
}

async function github(s, repo_id) {
  const base = "/repos/" + repo_id;
  for (const path of ["/work/issues", "/work/runs", "/work/pull-requests", base + "/issues", base + "/issues/4",
    base + "/pull-requests/5", base + "/pull-requests/5/diff"]) await s.get(path);
  await s.api("GET", "/github/attachments/ab12cdef-1234-4321-9012-abcdef123456", undefined,
    { accept: "image/*", "sec-fetch-site": "same-origin" });
  const { board } = await s.get("/project");
  const item_id = board.items[0].id;
  const status_id = board.statuses[2].id;
  await confirmed(s, "POST", "/project/items/" + item_id + "/status", { action: "project_move", item_id, status_id }, { status_id });
  const item = { repo_id, kind: "issue", number: 3 };
  await confirmed(s, "POST", "/project/items", { action: "project_add", ...item }, item);
  const act = (suffix, action, body) => confirmed(s, "POST", base + suffix, { repo_id, ...action }, body);
  await act("/issues/4/comments", { action: "comment", number: 4, kind: "issue" }, { body: "Test" });
  await act("/issues/4/state", { action: "issue_state", number: 4, state: "closed" }, { state: "closed" });
  await act("/pull-requests/5/comments", { action: "comment", number: 5, kind: "pull_request" }, { body: "Test" });
  await act("/pull-requests/5/reviewers", { action: "request_review", number: 5, reviewer: "octocat" }, { reviewer: "octocat" });
  // Keep the impact snapshot from racing the first repository attachment.
  const settings = await s.get("/settings");
  await s.api("PUT", "/settings", { ...settings, max_parallel: 1 });
  const hold = await start(s, "Queue demo: ponder");
  await until("occupied slot", async () => (await s.poll(hold)).session.status === "running");
  const review = await s.post(base + "/pull-requests/6/sessions", { preset: "review", permission_mode: "autonomous" });
  const impact = await s.post(base + "/pull-requests/5/impact", {});
  await s.post(hold + "/stop");
  await wait(s, "/sessions/" + review.session.id);
  const path = "/sessions/" + impact.session.id;
  await wait(s, path);
  await s.get(path + "/report");
  await s.api("PUT", "/settings", settings);
  const { head_sha } = await s.get(base + "/pull-requests/6");
  await act("/pull-requests/6/ready", { action: "mark_ready", number: 6 });
  const merge = { method: "rebase", head_sha };
  await act("/pull-requests/6/merge", { action: "merge", number: 6, ...merge }, { confirm: 6, ...merge });
  await s.post(base + "/pull-requests/5/send-ci", {});
  await act("/runs/9005/rerun", { action: "rerun", run_id: 9005 });
}

async function automation(s) {
  const draft = { name: "Schedule", enabled: false, trigger: { kind: "schedule", cron: "0 8 * * 1-5" },
    session: { prompt: "Check", permission_mode: "autonomous" } };
  await s.get("/automations/cron?expr=*/15%20*%20*%20*%20*");
  const made = await s.post("/automations", draft);
  const path = "/automations/" + made.id;
  await s.get("/automations");
  await s.get(path);
  await s.api("PUT", path, { ...draft, name: "Changed" });
  const run = await s.post(path + "/run", {});
  await wait(s, "/sessions/" + run.session_id);
  await s.get(path + "/runs");
  await s.api("DELETE", path);
}

async function lifecycle(s) {
  const path = await start(s, "Hold demo: ponder");
  await until("first answer", async () => (await s.poll(path + "/conversation")).events.some(e => e.body.type === "item_delta"));
  await s.post(path + "/messages", { text: "and more" });
  const { events: history } = await s.get(path + "/conversation");
  const input = history.find(e => e.body.text === "and more");
  await s.post(path + "/inputs/" + input.id + "/withdraw");
  await s.post(path + "/interrupt");
  await wait(s, path);
  await s.post(path + "/stop");
  await wait(s, path, "cancelled");
  const resume = await start(s, "Resume");
  await wait(s, resume);
  await s.post(resume + "/stop");
  await wait(s, resume, "cancelled");
  await s.post(resume + "/resume", { runner: "codex", model: "gpt-6" });
  await wait(s, resume);
  const active = await start(s, "Restart demo: busy");
  await until("running command", async () => (await s.poll(active + "/conversation")).events.some(e => e.body.item?.content.title === "sleep 600"));
  await s.get(active);
  await s.restart();
  await s.get(active);
  await events(s, active);
}

async function account(s) {
  await s.get("/browser");
  await s.get("/gcloud");
  await s.post("/gcloud/login", { remote: true });
  await until("login prompt", async () => (await s.poll("/gcloud")).login?.url);
  await s.post("/gcloud/login/code", { code: "4/good" });
  await until("fake gcloud", async () => (await s.poll("/gcloud")).signed_in);
  await s.api("DELETE", "/gcloud/login");

  if (s.mode === "public") {
    const { info, token } = await s.post("/tokens", { name: "test" });
    await s.get("/tokens");
    await s.call("GET", "/api/v1/me", undefined, { authorization: "Bearer " + token, cookie: "" });
    await s.api("DELETE", "/tokens/" + info.id);
    const { public_key } = await s.get("/push/key");
    const prefs = await s.get("/push/preferences");
    await s.api("PUT", "/push/preferences", { ...prefs, review: false });
    const push = await s.post("/push/subscriptions", { endpoint: "https://push.example.invalid/test",
      p256dh: public_key, auth: Buffer.alloc(16, 1).toString("base64url"), label: "test" });
    await s.get("/push/subscriptions");
    await s.api("DELETE", "/push/subscriptions/" + push.id);
    await s.call("POST", "/api/v1/push/test", {});
    await s.login();
    const sessions = await s.get("/auth/sessions");
    await s.api("DELETE", "/auth/sessions/" + sessions.find(entry => !entry.current).id);
    for (const [verb, path] of [["GET", "/browsers"], ["POST", "/browser/codes"],
      ["POST", "/browser/pair"], ["DELETE", "/browsers/nope"]]) await s.call(verb, "/api/v1" + path, {});
  } else {
    const { code } = await s.post("/browser/codes");
    await s.api("POST", "/browser/pair", { code }, { cookie: "", "x-calin-browser-key": "" });
    const list = await s.get("/browsers");
    await s.api("DELETE", "/browsers/" + list.find(entry => !entry.current).id);
    for (const [verb, path] of [["GET", "/auth/sessions"], ["DELETE", "/auth/sessions/nope"],
      ["GET", "/tokens"], ["POST", "/tokens"], ["DELETE", "/tokens/nope"], ["GET", "/push/key"],
      ["GET", "/push/preferences"], ["PUT", "/push/preferences"], ["GET", "/push/subscriptions"],
      ["POST", "/push/subscriptions"], ["DELETE", "/push/subscriptions/nope"], ["POST", "/push/test"]])
      await s.call(verb, "/api/v1" + path, {});
    await s.call("GET", "/auth/login");
    await s.call("GET", "/auth/callback");
  }
}

async function edges(s) {
  for (const path of ["/", "/tasks/example", "/favicon.svg", "/manifest.webmanifest", "/sw.js",
    "/api/v1//sessions", "/api/v1/../sessions", "/api/v1/sessions%2fother", "/api/v1/sessions/",
    "/api//v1/sessions", "/api/v1/unknown", "/api/v1/ws"]) await s.call("GET", path);
  for (const headers of [{ range: "bytes=0-8" }, { range: "bytes=999999-" }, { "if-none-match": "*" },
    { "if-modified-since": "Fri, 01 Jan 2100 00:00:00 GMT" }]) await s.call("GET", "/favicon.svg", undefined, headers);
  await s.call("POST", "/api/v1/sessions", Buffer.alloc(2 ** 21 + 1, 120));
  await s.call("POST", "/api/v1/mcp/missing", { jsonrpc: "2.0", id: 1, method: "initialize", params: {} });
  await s.ws("/ws", ["bad json"], "error");
  await s.ws("/ws", ['{"op":"subscribe","topic":"session:missing"}'], "error");
  await s.ws("/ws", ['{"op":"ping"}'], "pong");
}

async function dispatch(s) {
  const lead = await start(s, "Divide demo: orchestrate", { permission_mode: "ask" });
  const children = await until("two dispatched children", async () => {
    const list = (await s.poll("/sessions")).filter(child => child.parent_session_id === lead.split("/")[2]);
    return list.length === 2 && list.every(c => c.status === "waiting") && list.sort((a,b) => a.title.localeCompare(b.title));
  });
  await wait(s, lead);
  for (const child of children) {
    const path = "/sessions/" + child.id;
    const history = await s.get(path + "/conversation");
    const { request } = history.events.find(e => e.body.type === "permission_requested").body;
    await s.post(path + "/permissions/" + request.id, { decision: "allow" });
    await wait(s, path);
    await until("child report", async () => (await s.poll(lead + "/conversation")).events
      .some(e => e.body.type === "item_completed" && e.body.item.content.text?.startsWith('Got the report from "' + child.title)));
    await wait(s, lead);
  }
  await until("dispatch summary", async () => (await s.poll(lead + "/conversation")).events
    .some(e => e.body.item?.content.text?.startsWith("Summary: ")));
  await wait(s, lead);
  await s.get(lead + "/team");
}

async function terminals(s) {
  const path = await start(s, "Terminal");
  await wait(s, path);
  for (const prefix of ["", path]) {
    const messages = await s.ws(prefix + "/terminals/ws?cols=90&rows=25",
      ['{"op":"resize","cols":80,"rows":24}'], "exit", (message, peer) => {
        if (message.base64 === Buffer.from("ready\r\n").toString("base64")) peer.send(Buffer.from("answer\n"));
      });
    if (messages.at(-1).code !== 7) throw new Error("Missing terminal exit status");
  }
}
