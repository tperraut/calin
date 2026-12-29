import { spawn } from "node:child_process";
import { once } from "node:events";
import { mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import { freePort, runGit } from "../harness.mjs";
import { request, socket } from "./wire.mjs";

const gcloud = fileURLToPath(new URL("../fake-gcloud.sh", import.meta.url));

export async function until(description, probe) {
  const end = Date.now() + 15000;
  do {
    const value = await probe();
    if (value) return value;
    await sleep(20);
  } while (Date.now() < end);
  throw new Error("Timeout waiting for " + description);
}

export function processorSeconds(pid) {
  const fields = readFileSync("/proc/" + pid + "/stat", "utf8").split(") ")[1].split(" ");
  return (Number(fields[11]) + Number(fields[12])) / 100;
}

function launch(binary, args, env) {
  const child = spawn(binary, args, { env, cwd: env.HOME, detached: true, stdio: ["ignore", "pipe", "inherit"] });
  child.on("error", err => { child.failure = err; });
  return child;
}

async function stop(child) {
  if (!child?.pid || child.exitCode !== null || child.signalCode !== null) return;
  const exited = once(child, "exit");
  process.kill(-child.pid, "SIGKILL");
  await exited;
}

export async function withServer(binary, run) {
  const port = await freePort();
  const root = realpathSync(mkdtempSync(join(tmpdir(), "calin-load-")));
  const data = join(root, "data");
  const base = "http://127.0.0.1:" + port;
  const env = {
    PATH: process.env.PATH, HOME: root, TMPDIR: root, SHELL: fileURLToPath(new URL("./terminal.sh", import.meta.url)), LC_ALL: "C", TZ: "UTC", CALIN_LOG: "error",
    CALIN_HOME: data, CALIN_DRY_RUN: "1", CALIN_MOCK_DELAY_MS: "5",
    CALIN_GCLOUD_BIN: gcloud, CALIN_E2E_GCLOUD_STATE: join(root, "signed-in"),
    GIT_CONFIG_GLOBAL: "/dev/null", GIT_CONFIG_SYSTEM: "/dev/null", GIT_ALLOW_PROTOCOL: "file",
    GIT_AUTHOR_NAME: "e2e", GIT_AUTHOR_EMAIL: "e2e@example.invalid",
    GIT_COMMITTER_NAME: "e2e", GIT_COMMITTER_EMAIL: "e2e@example.invalid",
    GIT_COMMITTER_DATE: "2020-01-01T00:00:00Z", GIT_AUTHOR_DATE: "2020-01-01T00:00:00Z",
  };
  let child;
  async function started() {
    child = launch(resolve(binary), ["serve", "--home", data, "--bind", "127.0.0.1:" + port], env);
    child.stdout?.resume();
    await until("server startup", async () => {
      if (child.failure) throw child.failure;
      if (child.exitCode !== null) throw new Error(binary + " exited " + child.exitCode);
      try {
        return (await request(base, "GET", "/api/v1/health")).status === 200;
      } catch (e) {
        if (e.code !== "ECONNREFUSED" && e.code !== "ECONNRESET") throw e;
      }
    });
  }
  async function close() {
    await stop(child);
    rmSync(root, { force: true, recursive: true, maxRetries: 5 });
  }
  const interrupt = () => close().finally(() => process.exit(1));
  process.once("SIGINT", interrupt);
  process.once("SIGTERM", interrupt);
  try {
    await started();
    return await run({ root, base, pid: child.pid });
  } finally {
    process.off("SIGTERM", interrupt);
    process.off("SIGINT", interrupt);
    await close();
  }
}

export function repo(server, name) {
  const path = join(server.root, "code", name);
  mkdirSync(path, { recursive: true });
  writeFileSync(join(path, "README.md"), "# " + name + "\n");
  runGit(path, "init", "-q", "-b", "main");
  runGit(path, "add", "README.md");
  runGit(path, "commit", "-q", "-m", "initial");
  return path;
}

export function client(server) {
  const { base } = server;
  let headers = { origin: base };
  const call = (method, path, body) => request(base, method, path, body, headers);
  async function api(method, path, body) {
    const reply = await call(method, "/api/v1" + path, body);
    if (reply.status >= 400) throw new Error(method + " " + path + " " + reply.status + " " + JSON.stringify(reply.body));
    return reply.body;
  }
  const get = path => api("GET", path);
  const post = (path, body) => api("POST", path, body);
  async function login() {
    const reply = await call("POST", "/api/v1/browser/pair", {});
    const cookie = reply.headers["set-cookie"]?.[0];
    if (!cookie) throw new Error("No cookie " + reply.status + " " + JSON.stringify(reply.body));
    headers = { origin: base, cookie: cookie.split(";")[0], "x-calin-browser-key": reply.body.key };
    if (!(await get("/health")).dry_run) throw new Error("Server did not confirm dry run");
  }
  async function ws(path, commands, until, observe) {
    const reply = await socket(base, "/api/v1" + path, headers, commands, until, observe);
    if (reply.status !== 101 || !reply.messages.some(typeof until === "function" ? until : m => m.op === until))
      throw new Error("Socket " + path + " " + reply.status + " did not deliver " + until);
    return reply.messages;
  }
  return { ...server, login, call, api, get, post, ws };
}
