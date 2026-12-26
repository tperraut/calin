import { copyFileSync, mkdirSync, readdirSync } from "node:fs";
import { join, resolve } from "node:path";
import { DESKTOP, PHONE, start } from "./harness.mjs";

const [binary, fixture, task, marker, count = "100"] = process.argv.slice(2);
const runs = Number(count);
if (!binary || !fixture || !task || !marker || !Number.isSafeInteger(runs) || runs < 1) {
  throw new Error("Usage: node e2e/chat-open.mjs <binary> <sessions directory> <task id> <unique text in latest reply> [runs]");
}

const env = await start({
  binary: resolve(binary),
  shots: ".",
  serverEnv: (_, { scratch }) => {
    for (const id of readdirSync(fixture)) {
      const target = join(scratch, "home", "sessions", id);
      mkdirSync(target, { recursive: true });
      for (const file of ["session.json", "events.ndjson"]) {
        copyFileSync(join(fixture, id, file), join(target, file));
      }
    }
    return { HOME: scratch };
  },
});

async function timeOpen(page, fromClick) {
  const ready = await page.waitForFunction(({ marker, fromClick }) => {
    const composer = document.querySelector('main textarea[aria-label^="Message "]:enabled');
    const reply = [...document.querySelectorAll("main p, main li")].find((el) => el.textContent.includes(marker));
    const visible = (el) => {
      const box = el.getBoundingClientRect();
      return el.contains(document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2));
    };
    if (!composer || !reply || !visible(composer) || !visible(reply)) return false;
    const start = fromClick ? performance.getEntriesByName("open-chat").at(-1).startTime : 0;
    return new Promise((resolve) => requestAnimationFrame(() => resolve(performance.now() - start)));
  }, { marker, fromClick }, { timeout: 30000 });
  return ready.jsonValue();
}

async function openDesktop(storageState) {
  const { page, errors } = await env.open(DESKTOP, "conversation", { storageState });
  page.on("response", (response) => {
    if (response.status() >= 400) errors.push(`HTTP ${response.status()} on ${new URL(response.url()).pathname}`);
  });
  return { page, errors };
}

async function firstClick(storageState, lead) {
  const { page, errors } = await openDesktop(storageState);
  await page.goto(`${env.base}/tasks/${task}`, { waitUntil: "commit" });
  await page.waitForFunction(({ task, lead }) => {
    const link = document.querySelector(`[data-node="session:${task}"] a[href*="agent=${lead}"]`);
    if (!link || !link.getClientRects().length) return false;
    performance.mark("open-chat");
    link.click();
    return true;
  }, { task, lead });
  const ms = await timeOpen(page, true);
  const { inFlight } = await snapshotFor(page);
  if (errors.length) throw new Error(errors.join("\n"));
  await page.context().close();
  return { ms, inFlight };
}

async function snapshotFor(page) {
  const reads = await page.evaluate((id) => {
    const url = new URL(`/api/v1/sessions/${id}/conversation`, location.origin);
    const clicked = performance.getEntriesByName("open-chat").at(-1)?.startTime;
    return performance.getEntriesByType("resource")
      .filter((entry) => entry.name.startsWith(url.href))
      .map((entry) => ({
        duration: entry.duration,
        bytes: entry.decodedBodySize,
        recent: entry.name === url.href,
        inFlight: clicked !== undefined && entry.startTime <= clicked && entry.responseEnd > clicked,
      }));
  }, task);
  if (reads.length !== 1 || !reads[0].recent || !reads[0].bytes)
    throw new Error("Expected one recent planner snapshot and no full history");
  return reads[0];
}

async function checkOlderMessages(page, lead, phone = false) {
  const older = page.locator('[data-part="show-older"]');
  await older.waitFor({ timeout: 5000 });
  const list = page.getByRole("region", { name: "Conversation", exact: true });
  const anchor = await list.evaluateHandle((el, phone) => {
    const scroller = phone ? el.closest("main") : el;
    scroller.scrollTop = Math.floor(scroller.scrollHeight / 2);
    const box = scroller.getBoundingClientRect();
    const row = [...el.children].find((child) => {
      const bounds = child.getBoundingClientRect();
      return bounds.bottom > box.top + 32 && bounds.top < box.bottom;
    });
    if (!row) throw new Error("No message at the reading position");
    return { list: el, row, height: el.scrollHeight, top: row.getBoundingClientRect().top };
  }, phone);
  await older.evaluate((button) => button.focus({ preventScroll: true }));
  await page.keyboard.press("Enter");
  await page.waitForFunction(({ list, height }) => list.scrollHeight > height, anchor);
  const shift = await anchor.evaluate(async ({ row, top }) => {
    await new Promise(requestAnimationFrame);
    await new Promise(requestAnimationFrame);
    if (!row.isConnected) throw new Error("Prepending history removed the active message");
    return Math.abs(row.getBoundingClientRect().top - top);
  });
  if (shift > 2) throw new Error(`The reading position moved by ${shift}px`);
  const saved = await anchor.evaluate(({ row, list }) => ({
    index: [...list.children].indexOf(row),
    top: row.getBoundingClientRect().top,
    text: row.textContent,
  }));
  await page.waitForFunction(({ task, lead, phone }) => {
    const list = document.querySelector(phone ? "main" : '[role="region"][aria-label="Conversation"]');
    const ui = JSON.parse(localStorage.getItem("calin.app.ui.v1"));
    return ui?.places?.[task]?.[`scroll:${lead}`]?.startsWith(`${Math.round(list.scrollTop)}:`);
  }, { task, lead, phone });
  await page.reload();
  await page.waitForFunction(({ index, top, text }) => {
    const row = document.querySelector('[role="region"][aria-label="Conversation"]')?.children[index];
    return row?.textContent === text && Math.abs(row.getBoundingClientRect().top - top) <= 2;
  }, saved);
}

function report(name, times) {
  times.sort((a, b) => a - b);
  const percentile = (p) => Math.round(times[Math.ceil(times.length * p) - 1]);
  const under = times.filter((ms) => ms < 300).length;
  console.log(`${name} (ms) min ${Math.round(times[0])}, median ${percentile(0.5)}, p95 ${percentile(0.95)}, max ${percentile(1)}, under 300 ms ${under}/${times.length}`);
  if (under < 0.95 * times.length) process.exitCode = 1;
}

try {
  const { body: team } = await env.api("GET", `/sessions/${task}/team`);
  const lead = team.find((member) => member.session_id === task)?.agent_id;
  if (!lead) throw new Error("The fixture needs a task with a lead");
  const url = `${env.base}/tasks/${task}?agent=${lead}`;
  const { page: setup } = await env.open(DESKTOP, "pair");
  await setup.goto(`${env.base}/api/v1/health`);
  const storageState = await setup.context().storageState();
  await setup.context().close();
  const cold = [];
  const reload = [];
  const warm = [];
  const first = [];
  const snapshots = [];
  for (let i = 0; i < runs; i++) {
    const { page, errors } = await openDesktop(storageState);
    await page.goto(url, { waitUntil: "commit" });
    cold.push(await timeOpen(page, false));
    const snapshot = await snapshotFor(page);
    snapshots.push(snapshot.duration);
    await page.reload({ waitUntil: "commit" });
    reload.push(await timeOpen(page, false));
    await page.getByRole("tab", { name: "Flow", exact: true }).click();
    const link = page.locator(`[data-node="session:${task}"] a[href*="agent=${lead}"]`);
    await page.evaluate(() => document.addEventListener("click", () => performance.mark("open-chat"), { capture: true, once: true }));
    await link.click();
    warm.push(await timeOpen(page, true));
    await snapshotFor(page);
    if (i === 0) await checkOlderMessages(page, lead);
    if (errors.length) throw new Error(errors.join("\n"));
    await page.context().close();
    first.push(await firstClick(storageState, lead));
    console.log(JSON.stringify({ run: i + 1, freshMs: cold[i], reloadMs: reload[i], reopenMs: warm[i], firstClick: first[i], snapshot }));
  }
  report("Direct URL, fresh context", cold);
  report("Reload in the same tab", reload);
  report("Reopen from Flow", warm);
  report("First click as the Flow link appears", first.map((click) => click.ms));
  console.log(`Snapshot in flight on first click: ${first.filter((click) => click.inFlight).length}/${runs}`);
  report("Snapshot request and transfer", snapshots);
  const phone = await env.open(PHONE, "phone", { storageState });
  await phone.page.goto(url);
  await phone.page.waitForFunction(() => {
    const main = document.querySelector("main");
    return main?.scrollTop > 0 && main.scrollHeight - main.clientHeight - main.scrollTop <= 32;
  });
  await checkOlderMessages(phone.page, lead, true);
  if (phone.errors.length) throw new Error(phone.errors.join("\n"));
  await phone.page.context().close();
  console.log("Reading position preserved on desktop and phone");
} finally {
  await env.close();
}
