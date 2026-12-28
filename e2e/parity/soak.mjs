import { execFileSync } from "node:child_process";
import { readdirSync, readFileSync } from "node:fs";
import { setTimeout as sleep } from "node:timers/promises";
import { client, repo, until, withServer } from "./server.mjs";

const [binary, minutes = "480"] = process.argv.slice(2);
if (!binary || !(Number(minutes) > 0)) throw new Error("Usage: node soak.mjs <binary> [minutes]");

function usage(pid) {
  const status = readFileSync("/proc/" + pid + "/status", "utf8");
  const field = name => Number(new RegExp("^" + name + ":\\s+(\\d+)", "m").exec(status)[1]);
  const processes = execFileSync("ps", ["-g", String(pid), "-o", "pid="], { encoding: "utf8" }).trim().split("\n");
  const ticks = readFileSync("/proc/" + pid + "/stat", "utf8").split(") ")[1].split(" ");
  return { cpu_s: (Number(ticks[11]) + Number(ticks[12])) / 100, rss_mb: Math.round(field("VmRSS") / 102.4) / 10, threads: field("Threads"),
    files: readdirSync("/proc/" + pid + "/fd").length, children: processes.length - 1 };
}

async function soak(server) {
  const s = client(server);
  await s.login();
  await s.api("PUT", "/settings", { max_parallel: 10 });
  const code = await s.post("/repos", { path: repo(server, "code") });
  const end = Date.now() + Number(minutes) * 60000;
  const count = { sessions: 0, turns: 0, terminals: 0, sockets: 0, errors: 0 };

  async function turnEnds(id, after) {
    await until("turn of " + id, async () => {
      const { session } = await s.poll("/sessions/" + id);
      return session.head_seq > after && session.status === "review" && session;
    });
    count.turns++;
  }
  async function task(n) {
    const { session } = await s.post("/sessions", { prompt: "Task of worker " + n, permission_mode: "autonomous",
      repos: n % 2 ? [{ repo_id: code.id, mode: "write" }] : [] });
    count.sessions++;
    const path = "/sessions/" + session.id;
    await turnEnds(session.id, 0);
    for (let i = 0; i < 60 && Date.now() < end; i++) {
      const before = (await s.get(path)).session.head_seq;
      await s.post(path + "/messages", { text: "More " + "x".repeat(4096) });
      await turnEnds(session.id, before);
      await s.ws("/ws", [JSON.stringify({ op: "subscribe", topic: "session:" + session.id })], "subscribed");
      count.sockets++;
      await Promise.all([path, path + "/conversation", path + "/timeline", "/usage"].map(s.get));
      await sleep(2000);
    }
    await s.get("/sessions");
    if (n < 2) {
      await s.ws(path + "/terminals/ws?cols=90&rows=25", [Buffer.from("bye\n")], "exit");
      count.terminals++;
    }
    await s.post(path + "/archive");
  }
  async function worker(n) {
    while (Date.now() < end) {
      await task(n).catch(async error => {
        count.errors++;
        console.error(new Date().toISOString(), error.message);
        await sleep(2000);
      });
    }
  }
  async function watch(finished) {
    for (let next = Date.now(); !finished.done; await sleep(Math.max(0, next - Date.now()))) {
      console.log(JSON.stringify({ at: new Date().toISOString(), ...usage(server.pid), ...count }));
      next += Math.min(60000, Number(minutes) * 6000);
    }
  }
  const finished = { done: false };
  const watching = watch(finished);
  await Promise.all(Array.from({ length: 10 }, (_, n) => worker(n)));
  finished.done = true;
  await watching;
  await sleep(5000);
  console.log(JSON.stringify({ at: "end", ...usage(server.pid), ...count }));
}

await withServer(binary, "local", soak);
