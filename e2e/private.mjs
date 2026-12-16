// Private network mode end to end (docs/specs/2026-12-05-private-network.md): the real binary
// also listens on [::1], declared as its trusted private origin, a stand-in for a tailnet address
// that Linux and macOS both have. A phone-sized browser there sees only the pairing screen, pairs
// with a link made on loopback, then uses the app and its live socket.
//
// Usage: node private.mjs <path to calin binary> [screenshot dir]
// Exit codes: 0 every check passed, 1 a check failed or the run broke, 2 no browser available.

import { connect } from "node:net";
import { resolve } from "node:path";
import { DESKTOP, NoBrowser, PHONE, screenshotDir, start } from "./harness.mjs";

const binary = resolve(process.argv[2] ?? "../target/debug/calin");
const shots = screenshotDir(process.argv[3]);

/** The status line of `GET /` to `url`'s address naming `host`: fetch never sends a Host of its own. */
function statusFor(url, host) {
  return new Promise((done, fail) => {
    // Written, not ended: the server closes after its answer (`Connection: close`). Closing
    // this side first races with that answer.
    // An IPv6 hostname keeps its brackets in a URL; the socket wants the bare address.
    const socket = connect(Number(url.port), url.hostname.replace(/^\[(.*)\]$/, "$1"), () =>
      socket.write(`GET / HTTP/1.1\r\nHost: ${host}\r\nConnection: close\r\n\r\n`),
    );
    let answer = "";
    socket.on("data", (chunk) => (answer += chunk));
    socket.on("end", () => done(answer.split("\r\n")[0]));
    socket.on("error", fail);
  });
}

let env;
let privateBase;
try {
  env = await start({
    binary,
    shots,
    serverEnv: (port) => {
      privateBase = `http://[::1]:${port}`;
      return { CALIN_PRIVATE_URLS: privateBase };
    },
  });
} catch (error) {
  if (error instanceof NoBrowser) {
    console.log(`\nE2E SKIPPED: ${error.message}\nThis is not a pass.\n`);
    process.exit(2);
  }
  throw error;
}

let failed = false;
let current;
try {
  const { base, check, open, api } = env;
  const status = async (url, init) => (await fetch(url, init)).status;

  // Through the private origin, a stranger gets nothing but whether it is paired.
  check("through the private origin the API refuses a browser that is not paired", (await status(`${privateBase}/api/v1/sessions`)) === 403);
  check("so does health", (await status(`${privateBase}/api/v1/health`)) === 403);
  const browser = await (await fetch(`${privateBase}/api/v1/browser`)).json();
  check("no browser is ever the first through the private origin", browser.private_origin === true && browser.first === false, JSON.stringify(browser));
  const silent = await fetch(`${privateBase}/api/v1/browser/pair`, {
    method: "POST",
    headers: { origin: privateBase, "content-type": "application/json" },
    body: "{}",
  });
  check("and none pairs there without a code", silent.status === 403);
  check("the tool endpoint does not answer there", (await status(`${privateBase}/api/v1/mcp/x`, { method: "POST" })) !== 200);
  const otherHost = await statusFor(new URL(privateBase), "localhost");
  check("the private listener answers no other host", otherHost.includes(" 403 "), otherHost);
  check("loopback still reads as before", (await status(`${base}/api/v1/sessions`)) === 200);

  // The phone opens the private origin: the pairing screen, nothing of the app.
  const phone = await open(PHONE, "private-phone", { paired: false });
  current = phone;
  await phone.page.goto(`${privateBase}/`);
  await phone.bodyHas("over your private network", 15000);
  check(
    "an unpaired browser sees the pairing screen, not the app",
    (await phone.page.getByRole("navigation").count()) === 0 && (await phone.page.locator("header").count()) === 0,
  );
  await phone.shot("pair-screen");

  // The desk browser, on loopback, pairs first by itself and makes a link to the private origin.
  const desk = await open(DESKTOP, "private-desk");
  current = desk;
  await desk.page.goto(`${base}/settings/browser`);
  await desk.page.getByRole("button", { name: "Make a pairing link" }).click();
  const linkText = desk.page.locator('[data-part="pairing-link"]');
  await linkText.waitFor({ timeout: 10000 });
  const link = (await linkText.innerText()).trim();
  check("the pairing link made on loopback uses the private origin", link.startsWith(`${privateBase}/pair#code=`), link);
  await desk.shot("settings-browser");

  // The phone follows the link and pairs.
  current = phone;
  await phone.page.goto(link);
  await phone.page.getByRole("button", { name: "Pair this browser" }).click();
  await phone.page.getByRole("navigation").first().waitFor({ timeout: 15000 });
  check("once paired, the phone gets the app", true);
  // The cookie is scoped to /api.
  const cookies = await phone.page.context().cookies(`${privateBase}/api/v1/browser`);
  const cookie = cookies.find((c) => c.name === "calin_browser");
  check(
    "its cookie is HttpOnly and SameSite=Strict, without Secure over plain http",
    Boolean(cookie) && cookie.httpOnly && cookie.sameSite === "Strict" && !cookie.secure,
    JSON.stringify(cookie && { httpOnly: cookie.httpOnly, sameSite: cookie.sameSite, secure: cookie.secure }),
  );
  // An IPv6 private origin relies on 'self' for its socket: a policy has no IPv6 literal
  // (crates/calin-server/src/headers.rs). The IPv4 ws:// source is checked in
  // crates/calin-server/src/tests/private_network.rs.
  const policy = (await fetch(`${privateBase}/`)).headers.get("content-security-policy") ?? "";
  check("the page's policy lets the socket through 'self' only", policy.includes("connect-src 'self';"), policy);

  // A task started elsewhere reaches the open page through its socket: no reload.
  const eventSocket = `ws://${new URL(privateBase).host}/api/v1/ws`;
  let framesIn = 0;
  phone.page.on("websocket", (socket) => {
    if (socket.url().startsWith(eventSocket)) socket.on("framereceived", () => (framesIn += 1));
  });
  await phone.page.goto(`${privateBase}/`);
  await phone.page.getByRole("navigation").first().waitFor({ timeout: 15000 });
  const started = await api("POST", "/sessions", { prompt: "Seen from the phone", permission_mode: "autonomous" });
  check("a task starts on loopback", started.status === 201, String(started.status));
  await phone.bodyHas("Seen from the phone", 20000);
  check("and shows live on the paired phone", true);
  check("over the private origin's event socket", framesIn > 0, `${framesIn} frames from ${eventSocket}`);

  await phone.page.goto(`${privateBase}/settings/browser`);
  await phone.page.getByRole("button", { name: "Make a pairing link" }).click();
  await phone.page.locator('[data-part="pairing-link"]').waitFor({ timeout: 10000 });
  const phoneLink = (await phone.page.locator('[data-part="pairing-link"]').innerText()).trim();
  check("on the phone the link keeps the phone's own private origin", phoneLink.startsWith(`${privateBase}/pair#code=`), phoneLink);
  await phone.shot("settings-browser");

  // Before it paired, the phone was refused (403) and its socket too: those are expected.
  const realErrors = phone.errors.filter((e) => !/403|Failed to load resource|WebSocket/.test(e));
  check("no unexpected console error on the phone", realErrors.length === 0, JSON.stringify(realErrors).slice(0, 300));
  check("no console error on the desk", desk.errors.length === 0, JSON.stringify(desk.errors).slice(0, 300));

  failed = env.results.some((result) => !result.ok);
} catch (error) {
  console.log(`FAIL  the run broke: ${error.message.split("\n")[0]}`);
  await current?.shot("failure").catch(() => {});
  failed = true;
} finally {
  await env.close();
}

console.log(failed ? "\nE2E PRIVATE NETWORK FAILED" : `\nE2E PRIVATE NETWORK PASSED (${env.results.length} checks)`);
process.exit(failed ? 1 : 0);
