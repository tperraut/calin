import assert from "node:assert/strict";
import { test } from "node:test";
import { createServer } from "node:http";
import { existsSync } from "node:fs";
import { once } from "node:events";
import { createRequire } from "node:module";
import { differences, transcript } from "./compare.mjs";
import { request, socket } from "./wire.mjs";
import { routes, checkCoverage } from "./routes.mjs";
import { client, until, withServer } from "./server.mjs";

const { wsServer } = createRequire(import.meta.url)("playwright-core/lib/utilsBundle");
const ids = ["01ARZ3NDEKTSV4RRFFQ69G5FAV", "01ARZ3NDEKTSV4RRFFQ69G5FAW"];
const record = () => transcript({ root: "/tmp/example", port: 4680 });

test("JSON object order and fresh ids do not matter, array order and id reuse do", () => {
  const a = record();
  const b = record();
  a.add("creation", { body: { a: ids[0], b: ids[1] } });
  b.add("creation", { body: { b: ids[0], a: ids[1] } });
  assert.deepEqual(differences(a, b), []);
  a.add("read", { body: [ids[1], ids[0]] });
  b.add("read", { body: [ids[1], ids[0]] });
  assert.equal(differences(a, b).length, 2);
});

test("a new route requires a dedicated scenario", () => {
  const source = routes();
  assert.throws(() => checkCoverage([...source, "GET /new"], new Set(source)), /GET \/new/);
});

test("only the volatile part of a value and its length change", () => {
  const a = record();
  const b = record();
  function sample(log, spent_ms, length, flags) {
    log.add("GET /sessions", { headers: { "content-length": [String(length)], "set-cookie": ["test=123;" + flags] },
      body: { spent_ms, tokens_in: 1000000000000 + length } });
  }
  sample(a, 91, 52, "Secure");
  sample(b, 112, 53, "HttpOnly");
  assert.deepEqual(differences(a, b).map(d => d.split("  ")[0]),
    ["1 GET /sessions.body.tokens_in", "1 GET /sessions.headers.set-cookie.0"]);
  sample(a, 91, 52, "Secure");
  sample(b, 112, 52, "Secure");
  assert.match(differences(a, b).at(-1), /content-length.0  "51" != "50"/);
});

test("a machine reading may change, not disappear", () => {
  const a = record();
  const b = record();
  a.add("read", { headers: { "content-length": ["40"] }, body: { cpu_percent: 7, machine_used_bytes: 900, machine_total_bytes: 9 } });
  b.add("read", { headers: { "content-length": ["42"] }, body: { cpu_percent: 12, machine_used_bytes: 1000, machine_total_bytes: 9 } });
  assert.deepEqual(differences(a, b), []);
  a.add("read", { body: { cpu_percent: 7 } });
  b.add("read", { body: { cpu_percent: null } });
  assert.equal(differences(a, b).length, 1);
});

test("paths, commits and branch suffixes still identify the right session", () => {
  const a = record();
  const b = record();
  a.commit("a".repeat(40), "repo");
  b.commit("b".repeat(40), "repo");
  a.add("start", { body: { id: ids[0], sha: "a".repeat(40) } });
  b.add("start", { body: { id: ids[1], sha: "b".repeat(40) } });
  a.add("read", { body: ["/tmp/example/" + ids[0], "calin/task-9g5fav"] });
  b.add("read", { body: ["/tmp/example/" + ids[1], "calin/task-9g5faw"] });
  assert.deepEqual(differences(a, b), []);
  a.add("read", { body: "calin/task-9g5fav" });
  b.add("read", { body: "calin/task-9g5fav" });
  assert.equal(differences(a, b).length, 1);
});

test("proxy faults change status, remove a header, add null, swap a reference and drop a frame", async t => {
  await withServer(process.env.PARITY_REFERENCE ?? "target/release/calin", "local", async server => {
    const s = client(server);
    await s.login();
    const create = async prompt => {
      const { session } = await s.post("/sessions", { prompt, permission_mode: "autonomous" });
      await until("review", async () => (await s.poll("/sessions/" + session.id)).session.status === "review");
      return session.id;
    };
    const first = await create("First");
    const second = await create("Second");
    const proxy = createServer(async (req, res) => {
      const { headers, body } = await request(s.base, "GET", req.url, undefined, s.headers());
      delete headers["x-content-type-options"];
      body.session.selected_model = null;
      body.session.root_session_id = second;
      const changed = JSON.stringify(body);
      headers["content-length"] = [String(Buffer.byteLength(changed))];
      res.writeHead(409, headers);
      res.end(changed);
    });
    new wsServer({ server: proxy }).on("connection", peer => {
      peer.once("message", async command => {
        const messages = await s.ws("/ws", [command.toString()], "subscribed");
        messages.splice(-2, 1);
        for (const msg of messages) peer.send(JSON.stringify(msg));
      });
    });
    proxy.listen(0, "127.0.0.1");
    await once(proxy, "listening");
    t.after(() => proxy.close());
    async function run(url) {
      const log = record();
      const session = "/api/v1/sessions/" + first;
      log.add("start", { body: [first, second] });
      log.add("GET " + session, await request(url, "GET", session, undefined, s.headers()));
      const command = JSON.stringify({ op: "subscribe", topic: "session:" + first });
      log.add("GET /api/v1/ws", await socket(url, "/api/v1/ws", s.headers(), [command], "subscribed"));
      return log;
    }
    const diff = differences(await run(s.base), await run("http://127.0.0.1:" + proxy.address().port)).join("\n");
    assert.match(diff, /GET \/api\/v1\/sessions.*status  200 != 409/);
    assert.match(diff, /x-content-type-options.*!= <absent>/);
    assert.match(diff, /selected_model  <absent> != null/);
    assert.match(diff, /root_session_id  "<id0>" != "<id1>"/);
    assert.match(diff, /GET \/api\/v1\/ws.messages.*!= <absent>/);
  });
});

test("a failing scenario leaves neither a process nor a temporary home", async () => {
  const running = [];
  const fail = async server => {
    running.push({ pid: server.pid, root: server.root });
    throw new Error("seeded failure");
  };
  const binary = process.env.PARITY_REFERENCE ?? "target/release/calin";
  const results = await Promise.allSettled([withServer(binary, "local", fail), withServer(binary, "private", fail)]);
  for (const result of results) assert.equal(result.reason.message, "seeded failure");
  assert.equal(running.length, 2);
  assert.notEqual(running[0].root, running[1].root);
  for (const { pid, root } of running) {
    assert.equal(existsSync(root), false);
    assert.throws(() => process.kill(pid, 0), { code: "ESRCH" });
  }
});

test("the letter case of a connection option is no difference, another option is", () => {
  const [a, b, c] = ["upgrade", "Upgrade", "close"].map(value => {
    const log = record();
    log.add("GET /ws", { headers: { connection: [value] } });
    return log;
  });
  assert.deepEqual(differences(a, b), []);
  assert.equal(differences(a, c).length, 1);
});
