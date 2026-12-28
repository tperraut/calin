import { spawn } from "node:child_process";
import { once } from "node:events";
import { mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createInterface } from "node:readline";
import { setTimeout as sleep } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import { freePort, runGit } from "../harness.mjs";
import { request, socket } from "./wire.mjs";
import { transcript } from "./compare.mjs";

const provider = fileURLToPath(new URL("../../target/debug/examples/test-provider", import.meta.url));
const gcloud = fileURLToPath(new URL("../fake-gcloud.sh", import.meta.url));
const email = "alice@example.com";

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

export async function withServer(binary, mode, run, delay = 5) {
  const port = await freePort();
  const root = realpathSync(mkdtempSync(join(tmpdir(), "calin-parity-")));
  const data = join(root, "data");
  const local = "http://127.0.0.1:" + port;
  const base = { local, public: "http://localhost:" + port, private: "http://[::1]:" + port }[mode];
  const env = {
    PATH: process.env.PATH, HOME: root, TMPDIR: root, SHELL: fileURLToPath(new URL("./terminal.sh", import.meta.url)), LC_ALL: "C", TZ: "UTC", CALIN_LOG: "error",
    CALIN_HOME: data, CALIN_DRY_RUN: "1", CALIN_MOCK_DELAY_MS: String(delay),
    CALIN_GCLOUD_BIN: gcloud, CALIN_E2E_GCLOUD_STATE: join(root, "signed-in"),
    GIT_CONFIG_GLOBAL: "/dev/null", GIT_CONFIG_SYSTEM: "/dev/null", GIT_ALLOW_PROTOCOL: "file",
    GIT_AUTHOR_NAME: "e2e", GIT_AUTHOR_EMAIL: "e2e@example.invalid",
    GIT_COMMITTER_NAME: "e2e", GIT_COMMITTER_EMAIL: "e2e@example.invalid",
    GIT_COMMITTER_DATE: "2020-01-01T00:00:00Z", GIT_AUTHOR_DATE: "2020-01-01T00:00:00Z",
  };
  let oidc, child;
  async function restart() {
    await stop(child);
    child = launch(resolve(binary), ["serve", "--home", data, "--bind", "127.0.0.1:" + port], env);
    child.stdout?.resume();
    await until("server startup", async () => {
      if (child.failure) throw child.failure;
      if (child.exitCode !== null) throw new Error(binary + " exited " + child.exitCode);
      try {
        const probe = mode === "private" ? "/api/v1/browser" : "/api/v1/health";
        return (await request(base, "GET", probe)).status === 200;
      } catch (e) {
        if (e.code !== "ECONNREFUSED" && e.code !== "ECONNRESET") throw e;
      }
    });
  }
  async function close() {
    await Promise.all([stop(child), stop(oidc)]);
    rmSync(root, { force: true, recursive: true, maxRetries: 5 });
  }
  const interrupt = () => close().finally(() => process.exit(1));
  process.once("SIGINT", interrupt);
  process.once("SIGTERM", interrupt);
  try {
    if (mode === "private") env.CALIN_PRIVATE_URLS = base;
    if (mode === "public") {
      oidc = launch(provider, ["0", "calin-e2e", email], env);
      const lines = createInterface({ input: oidc.stdout });
      const [issuer] = await Promise.race([
        once(lines, "line", { signal: AbortSignal.timeout(10000) }),
        once(oidc, "exit").then(() => { throw new Error("test-provider exited"); }),
      ]);
      Object.assign(env, {
        CALIN_PUBLIC_URL: base, CALIN_UNSAFE_DEV_ALLOW_HTTP_LOOPBACK: "1",
        CALIN_OIDC_ISSUER: issuer, CALIN_OIDC_CLIENT_ID: "calin-e2e", CALIN_ALLOWED_USERS: email,
      });
    }
    await restart();
    const log = transcript({ root, port, issuer: env.CALIN_OIDC_ISSUER });
    const server = { root, data, local, base, mode, log, restart, issuer: env.CALIN_OIDC_ISSUER, get pid() { return child.pid; } };
    return await run(server);
  } finally {
    process.off("SIGTERM", interrupt);
    process.off("SIGINT", interrupt);
    await close();
  }
}

export function repo(server, name, root = server.root) {
  const path = join(root, "code", name);
  mkdirSync(path, { recursive: true });
  writeFileSync(join(path, "README.md"), "# " + name + "\n");
  runGit(path, "init", "-q", "-b", "main");
  runGit(path, "add", "README.md");
  runGit(path, "commit", "-q", "-m", "initial");
  server.log.commit(runGit(path, "rev-parse", "HEAD").trim(), name);
  return path;
}

export function client(server, record) {
  let auth = {};
  const { base, local, mode } = server;
  function headers(url) {
    return { origin: url, ...auth };
  }
  async function call(method, path, body, extra, url = base) {
    const reply = await request(url, method, path, body, { ...headers(url), ...extra });
    if (reply.body?.commit) {
      const actual = runGit(join(server.root, "home"), "rev-parse", "HEAD").trim();
      server.log.commit(actual, path);
    }
    record?.(method, path, reply);
    return reply;
  }
  async function api(method, path, body, extra) {
    const reply = await call(method, "/api/v1" + path, body, extra);
    if (reply.status >= 400) throw new Error(method + " " + path + " " + reply.status + " " + JSON.stringify(reply.body));
    return reply.body;
  }
  const get = path => api("GET", path);
  const post = (path, body) => api("POST", path, body);
  function cookie(reply) {
    const value = reply.headers["set-cookie"]?.find(line => !line.includes("=;"));
    if (!value) throw new Error("No cookie " + reply.status + " " + JSON.stringify(reply.body));
    return value.split(";")[0];
  }
  async function pair(url, data) {
    const reply = await call("POST", "/api/v1/browser/pair", data, {}, url);
    auth = { cookie: cookie(reply), "x-calin-browser-key": reply.body.key };
  }
  async function login() {
    if (mode === "public") {
      const start = await call("GET", "/auth/login?next=/settings");
      if (new URL(start.headers.location[0]).origin !== new URL(server.issuer).origin)
        throw new Error("Login did not redirect to the local test provider");
      const redirect = await fetch(start.headers.location[0], { redirect: "manual", signal: AbortSignal.timeout(5000) });
      const next = new URL(redirect.headers.get("location"));
      const finish = await call("GET", next.pathname + next.search, undefined, { cookie: cookie(start) });
      auth = { cookie: cookie(finish) };
    } else {
      await pair(local, {});
      if (mode === "private") {
        const { body } = await call("POST", "/api/v1/browser/codes", undefined, {}, local);
        auth = {};
        await pair(base, { code: body.code });
      }
    }
    if (!(await get("/health")).dry_run) throw new Error("Server did not confirm dry run");
  }
  async function ws(path, commands, until, observe) {
    const reply = await socket(base, "/api/v1" + path, headers(base), commands, until, observe);
    record?.("GET", "/api/v1" + path, reply);
    if (reply.status !== 101 || !reply.messages.some(typeof until === "function" ? until : m => m.op === until))
      throw new Error("Socket " + path + " " + reply.status + " did not deliver " + until);
    return reply.messages;
  }
  const poll = path => request(base, "GET", "/api/v1" + path, undefined, headers(base)).then(reply => reply.body);
  return { ...server, login, headers: () => headers(base), call, api, get, post, ws, poll };
}
