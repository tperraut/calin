// Starts the real server and a headless browser, and gives scenarios a small API.
//
// The server runs with CALIN_DRY_RUN=1 on a free port with a throwaway data
// directory, so nothing here needs an agent login or touches ~/.calin.

import { spawn, spawnSync } from "node:child_process";
import { copyFileSync, existsSync, mkdtempSync, rmSync, mkdirSync, writeFileSync } from "node:fs";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright-core";
import { browserCommand } from "./browser.mjs";

const fakePodman = fileURLToPath(new URL("./fake-podman.sh", import.meta.url));
const fakeGcloud = fileURLToPath(new URL("./fake-gcloud.sh", import.meta.url));
const defaultShots = fileURLToPath(new URL("../target/e2e/shots", import.meta.url));

export const PHONE = { width: 390, height: 844 };
export const DESKTOP = { width: 1440, height: 900 };

export function screenshotDir(override, subdir = "") {
  return override === undefined ? join(defaultShots, subdir) : resolve(override);
}

/** Runs git in `cwd` with a fixed identity and none of this machine's configuration. */
export function runGit(cwd, ...args) {
  const result = spawnSync("git", args, {
    cwd,
    env: {
      ...process.env,
      GIT_CONFIG_GLOBAL: "/dev/null",
      GIT_CONFIG_SYSTEM: "/dev/null",
      GIT_AUTHOR_NAME: "e2e",
      GIT_AUTHOR_EMAIL: "e2e@example.invalid",
      GIT_COMMITTER_NAME: "e2e",
      GIT_COMMITTER_EMAIL: "e2e@example.invalid",
    },
  });
  if (result.status !== 0) throw new Error(`git ${args.join(" ")} failed: ${result.stderr}`);
  return String(result.stdout);
}

export function freePort() {
  return new Promise((resolve, reject) => {
    const server = createServer();
    server.once("error", reject);
    server.listen(0, "127.0.0.1", () => {
      const { port } = server.address();
      server.close(() => resolve(port));
    });
  });
}

async function waitFor(url, what, timeoutMs = 20000) {
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    try {
      const response = await fetch(url);
      if (response.ok) return;
    } catch {
      // not up yet
    }
    if (Date.now() > deadline) throw new Error(`${what} did not answer at ${url}`);
    await new Promise((r) => setTimeout(r, 200));
  }
}

/** Starts one of `server/tools`, to end with `children`, and resolves with its address, which it prints first. */
export function startTool(command, args, children) {
  return new Promise((done, fail) => {
    const child = spawn(command, args, { stdio: ["ignore", "pipe", "ignore"], detached: true });
    children.push(child);
    let out = "";
    const timer = setTimeout(() => fail(new Error(`${command} printed no address`)), 10000);
    child.stdout.on("data", (chunk) => {
      out += chunk;
      const line = out.split("\n")[0].trim();
      if (out.includes("\n") && line) {
        clearTimeout(timer);
        done(line);
      }
    });
    child.once("error", fail);
  });
}

export class NoBrowser extends Error {}

/**
 * `serverEnv(port)` may return extra environment for the server (it replaces
 * the dry-run defaults it names), and `host` picks the name the browser uses
 * for it; public mode needs `localhost` to match its public URL. The server runs from a copy of
 * `binary` in the scratch folder when `copied` is set: an update replaces the file it runs from.
 */
export async function start({ binary, shots, serverEnv = () => ({}), host = "127.0.0.1", copied = false }) {
  const command = browserCommand();
  if (!command) throw new NoBrowser("no Chromium-family browser found; set CALIN_E2E_BROWSER");

  const scratch = mkdtempSync(join(tmpdir(), "calin-e2e-"));
  mkdirSync(shots, { recursive: true });
  const children = [];
  const stop = () => {
    for (const child of children) {
      try {
        process.kill(-child.pid, "SIGTERM");
      } catch {
        // already gone
      }
    }
    // The server may still write while it stops: retry what it fills meanwhile.
    rmSync(scratch, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
  };

  try {
    const gcloudState = join(scratch, "gcloud-signed-in");
    // What fake-podman.sh holds: a file per container.
    const containers = join(scratch, "engine", "held");
    mkdirSync(containers, { recursive: true });
    copyFileSync(fakePodman, join(scratch, "engine", "podman"));
    const port = await freePort();
    const base = `http://${host}:${port}`;
    const program = copied ? join(scratch, "calin") : binary;
    if (copied) copyFileSync(binary, program);
    const server = spawn(program, ["serve", "--home", join(scratch, "home"), "--bind", `127.0.0.1:${port}`], {
      env: {
        ...process.env,
        CALIN_DRY_RUN: "1",
        CALIN_MOCK_DELAY_MS: process.env.CALIN_MOCK_DELAY_MS ?? "30",
        // `demo: limit` resets in seconds, not hours, so a task is seen to continue by itself.
        CALIN_MOCK_LIMIT_RESET_MS: process.env.CALIN_MOCK_LIMIT_RESET_MS ?? "3000",
        // A `gcloud` that is signed in while the state file exists.
        CALIN_GCLOUD_BIN: fakeGcloud,
        CALIN_E2E_GCLOUD_STATE: gcloudState,
        CALIN_CONTAINER_BIN: join(scratch, "engine", "podman"),
        ...(await serverEnv(port, { scratch, children })),
      },
      stdio: "ignore",
      detached: true,
    });
    children.push(server);
    await waitFor(`${base}/api/v1/health`, "the calin server");

    const debugPort = await freePort();
    const browserProcess = spawn(
      command[0],
      [
        ...command.slice(1),
        "--headless=new",
        "--disable-gpu",
        `--remote-debugging-port=${debugPort}`,
        `--user-data-dir=${join(scratch, "profile")}`,
        "about:blank",
      ],
      { stdio: "ignore", detached: true },
    );
    children.push(browserProcess);
    await waitFor(`http://127.0.0.1:${debugPort}/json/version`, "the browser");
    const browser = await chromium.connectOverCDP(`http://127.0.0.1:${debugPort}`);

    const results = [];
    const check = (name, ok, detail = "") => {
      results.push({ name, ok: Boolean(ok), detail });
      console.log(`${ok ? "PASS" : "FAIL"}  ${name}${detail ? `  ${detail}` : ""}`);
    };

    // Local mode: only a paired browser confirms merges, comments and deletions (GitHub work
    // spec, section 7). Each context is its own browser: the first pairs, the others with a code.
    let paired;
    async function pair(context) {
      // Public mode answers 401 before sign-in, and has nothing to pair after it.
      const answer = await fetch(`${base}/api/v1/browser`);
      if (!answer.ok || (await answer.json()).public) return;
      let data = {};
      if (paired !== undefined) {
        // As the first browser asks, with its two halves; it may be closed by now.
        const headers = { origin: base, cookie: paired.cookie, "x-calin-browser-key": paired.key };
        const code = await fetch(`${base}/api/v1/browser/codes`, { method: "POST", headers });
        data = { code: (await code.json()).code };
      }
      const made = await context.request.post(`${base}/api/v1/browser/pair`, { headers: { origin: base }, data });
      if (made.status() !== 201) throw new Error(`could not pair a browser: ${made.status()}`);
      // The cookie is in the context's jar; the key goes where the page keeps it.
      const { key } = await made.json();
      await context.addInitScript((value) => localStorage.setItem("calin.browserKey.v1", JSON.stringify(value)), key);
      const cookie = made.headers()["set-cookie"].split(";")[0];
      paired ??= { cookie, key };
    }

    /**
     * A fresh page at a viewport, paired unless `paired` is false. Console errors and uncaught
     * exceptions are collected.
     */
    async function open(viewport, label, { storageState, paired = !storageState } = {}) {
      const context = await browser.newContext({ viewport, deviceScaleFactor: 2, storageState });
      if (paired) await pair(context);
      const page = await context.newPage();
      const errors = [];
      page.on("console", (message) => {
        if (message.type() === "error") errors.push(message.text());
      });
      page.on("pageerror", (error) => errors.push(String(error)));
      const shot = (name) => page.screenshot({ path: join(shots, `${label}-${name}.png`) });
      const bodyHas = (text, timeout = 30000) =>
        page.waitForFunction((t) => document.body.innerText.includes(t), text, { timeout });
      return { page, errors, shot, bodyHas };
    }

    /**
     * Calls the server's REST API directly, for setup and for verifying what the UI did. It sends
     * the first browser's two halves, as the web app does: a route that makes an agent act needs a
     * paired browser (GitHub work spec, section 7.1). `{ stranger: true }` sends neither.
     */
    async function api(method, path, body, { stranger = false } = {}) {
      const headers = body === undefined ? {} : { "content-type": "application/json" };
      if (!stranger && paired !== undefined) {
        headers.cookie = paired.cookie;
        headers["x-calin-browser-key"] = paired.key;
      }
      const response = await fetch(`${base}/api/v1${path}`, {
        method,
        headers,
        body: body === undefined ? undefined : JSON.stringify(body),
      });
      const text = await response.text();
      return { status: response.status, body: text ? JSON.parse(text) : null };
    }

    /**
     * A throwaway git clone with one commit. By default it lives under `repos/`
     * and is registered with the server; pass `under` to put it elsewhere and
     * leave it unregistered, for the server to discover.
     */
    async function repo(name, files, { under } = {}) {
      const dir = join(scratch, under ?? "repos", name);
      mkdirSync(dir, { recursive: true });
      for (const [file, content] of Object.entries(files)) {
        mkdirSync(join(dir, file, ".."), { recursive: true });
        writeFileSync(join(dir, file), content);
      }
      const git = (...args) => runGit(dir, ...args);
      git("init", "-q", "-b", "main");
      git("add", "-A");
      git("commit", "-q", "-m", "initial");
      if (under !== undefined) return { name, path: dir };
      const registered = await api("POST", "/repos", { path: dir });
      if (registered.status !== 201) throw new Error(`could not register ${name}: ${JSON.stringify(registered.body)}`);
      return registered.body;
    }

    return {
      base,
      scratch,
      api,
      /** Signs the fake `gcloud` out. The server asks again at once: ending a login drops its answer. */
      async signOutGcloud() {
        rmSync(gcloudState, { force: true });
        await api("DELETE", "/gcloud/login");
      },
      /** Puts a container in the fake engine, or tells whether it is still there. */
      container: {
        put: (id, { session, name, rm = false }) => writeFileSync(join(containers, id), `session=${session} name=${name} rm=${rm}\n`),
        exists: (id) => existsSync(join(containers, id)),
      },
      repo,
      check,
      open,
      results,
      async close() {
        await browser.close().catch(() => {});
        stop();
      },
    };
  } catch (error) {
    stop();
    throw error;
  }
}
