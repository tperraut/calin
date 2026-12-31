// Calin updates itself (docs/specs/2026-12-30-releases-and-updates.md, section 6): a real 1.0.0,
// run from a copy, first gets a version that does not start and goes back, then one that does. A
// stand-in plays GitHub, and holds each download until the page's lock was checked.
//
// Usage: node update.mjs <folder with the binaries old, broken and new> <path to releases> [screenshot dir]
// Exit codes: 0 every check passed, 1 a check failed or the run broke, 2 no browser available.

import { existsSync } from "node:fs";
import { join, resolve } from "node:path";
import { DESKTOP, NoBrowser, PHONE, screenshotDir, start, startTool } from "./harness.mjs";

const binaries = resolve(process.argv[2] ?? "../target/go/update");
const releases = resolve(process.argv[3] ?? "../target/go/releases");
const shots = screenshotDir(process.argv[4], "update");

const NOTES = [
  "### Features",
  "",
  "- **Updates:** Calin finds its new versions and installs them when you confirm",
  "- **Settings:** choose how often it looks",
  "",
  "### Fixes",
  "",
  "- a <b>tag</b> is drawn, and ![an image](https://example.com/x.png) is a link",
  ...Array.from({ length: 80 }, (_, i) => `- **store:** fix number ${i + 1} of a long list, with its [commit](https://github.com/tperraut/calin/commit/${"0".repeat(40)})`),
  `- ${"unbroken".repeat(40)}`,
].join("\n");

let github;
async function tell(path, body = "") {
  const answer = await fetch(`${github}${path}`, { method: "POST", body });
  if (!answer.ok) throw new Error(`${path}: ${await answer.text()}`);
}
const publish = (version, name) =>
  tell(`/publish?${new URLSearchParams({ tag: `v${version}`, binary: join(binaries, name) })}`, NOTES);

let env;
try {
  env = await start({
    binary: join(binaries, "old"),
    copied: true,
    shots,
    serverEnv: async (_port, { children }) => {
      github = await startTool(releases, [], children);
      await publish("1.1.0", "broken");
      // A task that is still running when the update stops it.
      return { CALIN_UNSAFE_DEV_UPDATE_URL: github, CALIN_MOCK_DELAY_MS: "60000" };
    },
  });
} catch (error) {
  if (error instanceof NoBrowser) {
    console.log(`\nE2E SKIPPED: ${error.message}\nThis is not a pass.\n`);
    process.exit(2);
  }
  throw error;
}

const loader = (page) => page.getByRole("dialog", { name: /^Updating Calin/ });
const updateButton = (page) => page.getByRole("button", { name: /^New calin version .* available !$/ });
const updateDialog = (page) => page.getByRole("dialog", { name: /^Update Calin to / });
const shownVersion = async (page) => (await page.locator("nav > header a").first().innerText()).trim();
/** A mark a page loses when it loads again. */
const mark = (page) => page.evaluate(() => void (window.e2eMark = true));
const reloaded = (page) => page.waitForFunction(() => window.e2eMark === undefined, undefined, { timeout: 30000 });

let failed = false;
let current;
try {
  const { api, base, check, open, scratch } = env;
  const running = async () => (await api("GET", "/update")).body.running_tasks;
  const startTask = async (prompt) => {
    const made = await api("POST", "/sessions", { prompt, permission_mode: "autonomous", repos: [] });
    if (made.status !== 201) throw new Error(`could not start a task: ${JSON.stringify(made.body)}`);
    for (let tries = 0; tries < 100 && (await running()) === 0; tries += 1) await new Promise((r) => setTimeout(r, 100));
    return made.body.session.id;
  };
  const statusOf = async (id) => (await api("GET", `/sessions/${id}`)).body.session.status;

  const desk = await open(DESKTOP, "desk");
  const phone = await open(PHONE, "phone");
  current = desk;
  const page = desk.page;
  const second = await page.context().newPage();
  const tabs = [page, second, phone.page];
  await page.goto(`${base}/github/issues`);
  await page.locator('nav > header a[href="/new"]').click();
  await page.waitForURL(`${base}/new`);
  await second.goto(`${base}/settings/behaviour`);
  await phone.page.goto(`${base}/settings`);
  await Promise.all(tabs.map((tab) => updateButton(tab).waitFor({ timeout: 15000 })));
  check("an icon tells of the update in the status bar, and in the phone's top bar", (await shownVersion(page)) === "Calin - v1.0.0" && (await updateButton(page.locator("footer")).isVisible()) && (await updateButton(phone.page.locator("header")).isVisible()));
  await updateButton(page).hover();
  await page.getByRole("tooltip").filter({ hasText: /^New calin version 1\.1\.0 available !$/ }).waitFor({ timeout: 3000 });
  check("its tooltip names the new version", true);
  await desk.shot("button");

  // ---- The dialog.
  await updateButton(page).click();
  await updateDialog(page).waitFor();
  check("with no task running the dialog warns of none", !/running\./.test(await updateDialog(page).innerText()));
  const stopped = await startTask("Rewrite the parser");
  await updateDialog(page).getByText("1 task is still running.").waitFor({ timeout: 10000 });
  const said = await updateDialog(page).innerText();
  check("a task started meanwhile is counted in the open dialog, which names both versions", said.includes("Update Calin to 1.1.0") && said.includes("Version 1.0.0 runs now"));
  const notes = updateDialog(page).getByRole("region", { name: "Release notes" });
  check("the notes draw their HTML and load no image", (await notes.locator("b").first().innerText()) === "tag" && (await notes.locator("img").count()) === 0);
  await desk.shot("dialog");
  await updateButton(phone.page).click();
  await updateDialog(phone.page).getByText("1 task is still running.").waitFor();
  for (const [name, tab] of [["desk", page], ["phone", phone.page]]) {
    const fit = await updateDialog(tab).evaluate((card) => {
      const region = card.querySelector('[aria-label="Release notes"]');
      const inside = (one) => one.getBoundingClientRect().top >= 0 && one.getBoundingClientRect().bottom <= window.innerHeight;
      return {
        whole: inside(card) && [...card.querySelectorAll("h2, button")].every(inside) && card.scrollHeight <= card.clientHeight,
        scrolls: region.scrollHeight > region.clientHeight && region.clientHeight >= 96,
        narrow: region.scrollWidth <= region.clientWidth && document.documentElement.scrollWidth <= window.innerWidth,
      };
    });
    check(`with a long changelog the ${name}'s dialog fits, and only the notes scroll`, Object.values(fit).every(Boolean), JSON.stringify(fit));
  }
  await phone.shot("dialog");
  await updateDialog(phone.page).getByRole("button", { name: "Cancel" }).click();

  /** Confirms the update on the desk, and waits until every tab is locked. */
  async function update() {
    if (!(await updateDialog(page).isVisible())) await updateButton(page).click();
    await Promise.all(tabs.map(mark));
    await updateDialog(page).getByRole("button", { name: "Update", exact: true }).click();
    await Promise.all(tabs.map((tab) => loader(tab).waitFor({ timeout: 10000 })));
  }

  // ---- The lock, while the download waits, then a version that does not start.
  await update();
  check("every open tab is locked, and says what happens", (await Promise.all(tabs.map((tab) => loader(tab).getByRole("status").innerText()))).every((text) => text.startsWith("Downloading")));
  await desk.shot("loader");
  await phone.shot("loader");
  const search = await page.locator('nav > header a[href="/search"]').boundingBox();
  await page.mouse.click(search.x + search.width / 2, search.y + search.height / 2);
  await page.keyboard.press("Control+k");
  await page.keyboard.press("Escape");
  await page.keyboard.press("Escape");
  await page.keyboard.press("Tab");
  await page.keyboard.type("typed under the lock");
  const focused = () => page.evaluate(() => document.activeElement === document.body || document.activeElement?.closest("dialog") !== null);
  check("clicks, shortcuts, Escape, Tab and typing do nothing", page.url() === `${base}/new` && (await loader(page).isVisible()) && (await focused()));
  await page.evaluate(() => history.back());
  await page.waitForTimeout(500);
  check("Back leaves the page where it is", page.url() === `${base}/new` && (await page.getByRole("heading", { name: "New task", includeHidden: true }).count()) === 1);
  const late = await page.context().newPage();
  await late.goto(`${base}/settings`);
  await loader(late).waitFor({ timeout: 10000 });
  check("a tab opened during the update is locked too", true);
  await late.close();

  await tell("/continue");
  await Promise.all(tabs.map((tab) => loader(tab).waitFor({ state: "detached", timeout: 30000 })));
  await Promise.all(tabs.map((tab) => tab.getByRole("alert").filter({ hasText: "Calin 1.1.0 did not start. Version 1.0.0 is back." }).waitFor({ timeout: 5000 })));
  check("a version that does not start gives way to the previous one, and every tab says why", (await page.getByRole("alert").first().innerText()).includes("broken on purpose"));
  check("nothing was typed or reloaded under the lock", (await page.evaluate(() => window.e2eMark === true)) && (await page.getByRole("combobox", { name: "What should be done" }).inputValue()) === "");
  check("the task that ran is marked failed", (await statusOf(stopped)) === "failed");
  await desk.shot("went-back");

  // ---- Check now finds the next version, which starts.
  await publish("1.2.0", "new");
  await second.getByRole("button", { name: "Check now" }).click();
  await second.getByText("Version 1.2.0 is available").waitFor({ timeout: 10000 });
  check("Check now finds a newer version", (await second.getByText("Last checked just now.").count()) === 1);
  await second.getByRole("alert").getByRole("button", { name: "Dismiss notification" }).click();
  await second.mouse.move(DESKTOP.width / 2, 0);
  const interval = second.getByRole("textbox", { name: "Minutes between looks for a new version" });
  check("it looks every 15 minutes unless told otherwise", (await interval.inputValue()) === "15");
  await interval.fill("30");
  await second.getByRole("button", { name: "Save", exact: true }).click();
  await second.getByText("Saved.", { exact: true }).waitFor({ timeout: 5000 });
  check("the typed interval is saved", (await api("GET", "/settings")).body.update_check_minutes === 30);
  await interval.scrollIntoViewIfNeeded();
  await second.screenshot({ path: join(shots, "desk-setting.png") });
  await page.getByRole("button", { name: "New calin version 1.2.0 available !" }).waitFor({ timeout: 10000 });
  await page.getByRole("button", { name: "Dismiss notification" }).click();
  await startTask("Write the changelog");
  // The old app's worker, which a browser may still have: the reload must not come from it.
  await second.evaluate(() => navigator.serviceWorker.register("/sw.js").then(() => undefined));
  await update();
  await tell("/continue");
  await Promise.all(tabs.map(reloaded));
  await Promise.all([page, second].map((tab) => tab.getByText("Calin - v1.2.0").waitFor({ timeout: 15000 })));
  check("every tab reloads by itself on the new version, and is free", (await Promise.all(tabs.map((tab) => loader(tab).count()))).every((count) => count === 0));
  await phone.page.getByRole("heading", { name: "Settings" }).first().waitFor();
  check("nothing is left to update", (await Promise.all(tabs.map((tab) => updateButton(tab).count()))).every((count) => count === 0));
  await second.waitForFunction(async () => (await navigator.serviceWorker.getRegistrations()).length === 0, undefined, { timeout: 10000 });
  check("no service worker stays, and the page came from the server", await second.evaluate(() => navigator.serviceWorker.controller === null && performance.getEntriesByType("navigation")[0].workerStart === 0));
  check("the previous version is kept beside the new one", existsSync(join(scratch, "calin.previous")));

  // ---- The status bar's icon looks for an update when none is known.
  const lookButton = page.locator("footer").getByRole("button", { name: "Look for a new version of Calin" });
  await lookButton.click();
  await page.getByText("Calin v1.2.0 is the latest version.").waitFor({ timeout: 10000 });
  check("without an update the icon stays, and a click says that this version is the latest", (await lookButton.isVisible()) && (await updateDialog(page).count()) === 0);
  await desk.shot("latest");
  await publish("1.3.0", "new");
  await lookButton.click();
  await page.getByRole("dialog", { name: "Update Calin to 1.3.0" }).waitFor({ timeout: 10000 });
  check("a click that finds an update opens its dialog", await updateButton(page.locator("footer")).isVisible());
  await updateDialog(page).getByRole("button", { name: "Cancel" }).click();

  await page.locator('nav > header a[href="/search"]').click();
  await page.waitForURL(`${base}/search`);
  // What a page logs while its server is away.
  const real = [...desk.errors, ...phone.errors].filter((e) => !/WebSocket connection|Failed to load resource/.test(e));
  check("no unexpected console error", real.length === 0, JSON.stringify(real).slice(0, 300));

  failed = env.results.some((result) => !result.ok);
} catch (error) {
  console.log(`FAIL  the run broke: ${error.message.split("\n")[0]}`);
  await current?.shot("failure").catch(() => {});
  failed = true;
} finally {
  await env.close();
}

console.log(failed ? "\nE2E UPDATE FAILED" : `\nE2E UPDATE PASSED (${env.results.length} checks)`);
process.exit(failed ? 1 : 0);
