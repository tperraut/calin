import { execFileSync } from "node:child_process";
import assert from "node:assert/strict";
import { client, processorSeconds, until, withServer } from "./server.mjs";

const binary = process.argv[2];
if (!binary) throw new Error("Usage: node load.mjs <binary>");

function stats(samples) {
  const values = samples.toSorted((a, b) => a - b);
  const middle = Math.floor(values.length / 2);
  const median = values.length % 2 ? values[middle] : (values[middle - 1] + values[middle]) / 2;
  return { n: values.length, min: values[0], median,
    p99: values[Math.ceil(values.length * 0.99) - 1], max: values.at(-1) };
}

async function measure(operation) {
  const start = performance.now();
  await operation();
  return performance.now() - start;
}

async function processor(s, running) {
  await s.post("/sessions/" + running + "/interrupt");
  const { session } = await s.post("/sessions", { prompt: "Short messages", permission_mode: "autonomous" });
  const path = "/sessions/" + session.id;
  const settled = after => until("the end of a turn", async () => {
    const { session } = await s.get(path);
    return session.head_seq > after && session.status === "review" && session;
  });
  let { head_seq } = await settled(0);
  async function cost(times, operation) {
    const before = processorSeconds(s.pid);
    for (let i = 0; i < times; i++) await operation();
    return (processorSeconds(s.pid) - before) * 1000 / times;
  }
  const message = await cost(60, async () => {
    await s.post(path + "/messages", { text: "x".repeat(4096) });
    ({ head_seq } = await settled(head_seq));
  });
  const read = {};
  for (const name of ["", "/conversation", "/timeline"]) read["session" + name] = await cost(400, () => s.get(path + name));
  read.list = await cost(400, () => s.get("/sessions"));
  read.usage = await cost(400, () => s.get("/usage"));
  read.replay = await cost(200, () => s.ws("/ws", [JSON.stringify({ op: "subscribe", topic: "session:" + session.id })], "subscribed"));
  return { message, ...read };
}

async function load(server) {
  const s = client(server);
  const started = performance.now();
  const rss = [];
  function sample(phase) {
    const bytes = Number(execFileSync("ps", ["-p", String(server.pid), "-o", "rss="], { encoding: "utf8" })) * 1024;
    assert.ok(bytes > 0);
    rss.push({ phase, elapsed_ms: performance.now() - started, bytes });
  }
  sample("idle");
  await s.login();
  await s.api("PUT", "/settings", { max_parallel: 10 });
  const agents = await Promise.all(Array.from({ length: 10 }, async (_, i) => {
    const start = performance.now();
    const { session } = await s.post("/sessions", { prompt: "Task " + i + " demo: ponder", permission_mode: "autonomous" });
    const text = msg => msg.event?.body.delta?.kind === "text";
    let answer;
    await s.ws("/ws", [JSON.stringify({ op: "subscribe", topic: "session:" + session.id })], text, message => {
      if (text(message)) answer ??= performance.now() - start;
    });
    return { id: session.id, answer };
  }));
  sample("started");
  const sessions = await s.get("/sessions");
  assert.equal(sessions.filter(s => s.status === "running").length, 10);
  const path = "/sessions/" + agents[0].id;
  for (let i = 0; i < 64; i++) {
    await s.post(path + "/messages", { text: i + " " + "x".repeat(128 * 1024) });
    if (i % 16 === 15) sample("log");
  }
  const { session } = await s.get(path);
  const list = [], page = [], conversation = [], html = [], replay = [];
  for (let i = 0; i < 200; i++) {
    list.push(await measure(() => s.get("/sessions")));
    page.push(await measure(() => s.get(path)));
    conversation.push(await measure(() => s.get("/sessions/" + agents[1].id + "/conversation")));
    html.push(await measure(async () => {
      const response = await s.call("GET", "/tasks/" + session.id);
      assert.equal(response.status, 200);
      assert.match(response.headers["content-type"][0], /text\/html/);
    }));
    if (i % 40 === 39) sample("read");
  }
  let bytes;
  for (let i = 0; i < 5; i++) {
    const start = performance.now();
    const frames = await s.ws("/ws", [JSON.stringify({ op: "subscribe", topic: "session:" + session.id })], "subscribed", msg => {
      if (msg.op === "subscribed") replay.push(performance.now() - start);
    });
    assert.equal(frames.at(-1).head_seq, session.head_seq);
    assert.equal(frames.length, session.head_seq + 1);
    bytes = 0;
    for (const [index, msg] of frames.slice(0, -1).entries()) {
      assert.equal(msg.event.seq, index + 1);
      bytes += Buffer.byteLength(JSON.stringify(msg.event));
    }
    assert.ok(bytes >= 8 * 1024 ** 2);
    sample("replay");
  }
  const processor_ms = process.platform === "linux" ? await processor(s, agents.at(-1).id) : null;
  return { agents: agents.length, processor_ms, rss, peak_sampled_bytes: Math.max(...rss.map(r => r.bytes)),
    start_to_answer_ms: stats(agents.map(a => a.answer)), session_list_ms: stats(list), session_page_ms: stats(page),
    conversation_ms: stats(conversation), html_ms: stats(html), replay_ms: stats(replay), replay_events: session.head_seq, replay_bytes: bytes };
}

console.log(JSON.stringify(await withServer(binary, "local", load), null, 2));
