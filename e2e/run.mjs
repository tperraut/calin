// Usage: node run.mjs <path to calin binary> [screenshot dir]
// Exit codes: 0 every check passed, 1 a check failed or the run broke, 2 no browser available.

import { existsSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { resolve } from "node:path";
import { DESKTOP, NoBrowser, PHONE, runGit, start } from "./harness.mjs";

const binary = resolve(process.argv[2] ?? "../target/debug/calin");
const shots = resolve(process.argv[3] ?? "./shots");

let env;
try {
  env = await start({ binary, shots });
} catch (error) {
  if (error instanceof NoBrowser) {
    console.log(`\nE2E SKIPPED: ${error.message}\nThis is not a pass.\n`);
    process.exit(2);
  }
  throw error;
}

const PROMPT = 'textarea[placeholder="Describe what the agent should do"]';
const MESSAGE = 'textarea[placeholder="Message the agent"]';
const TRANSCRIPT = '[aria-label="Transcript"]';
/** The setup command of delta-web: as slow as `<scratch>/setup-sleep` says, failing while `break-setup` is there. */
const SETUP = (scratch) =>
  `echo "preparing delta-web"; sleep "\$(cat ${scratch}/setup-sleep 2>/dev/null || echo 0)"; ` +
  `echo "installing"; if [ -e ${scratch}/break-setup ]; then echo "setup is broken on purpose"; exit 1; fi`;

/** Sets the composer's Permissions pill to Ask, for a session whose requests the scenario answers. */
async function askFirst(page) {
  await page.getByRole("button", { name: /^Permissions/ }).click();
  await page.locator('dialog[aria-label="Permissions"]').getByRole("radio", { name: /^Ask/ }).check();
  await page.keyboard.press("Escape");
}

let failed = false;
let current;
try {
  const { base, api, check, open, repo } = env;

  await repo("alpha-svc", { "README.md": "# alpha service\n", "src/main.rs": "fn main() {}\n" });
  await repo("beta-web", { "README.md": "# beta web\n" });

  // ---- A two-repo session on a phone, answering permission requests.
  const phone = await open(PHONE, "phone");
  current = phone;
  let page = phone.page;
  const tab = (name) => page.getByRole("tab", { name }).first();
  const allowOn = (p) => p.getByRole("button", { name: /^allow$/i });
  const allow = () => allowOn(page);

  await page.goto(`${base}/`);
  await page.waitForSelector(PROMPT);
  check("dry run is announced", (await page.textContent("body")).includes("Dry run"));
  await page.fill(PROMPT, "Add a health check endpoint\nand cover it with a test.");
  // The composer's options are pills; Repos opens the repo picker as a sheet.
  const reposPill = page.getByRole("button", { name: /^Repos/ });
  await reposPill.click();
  await page.getByRole("checkbox", { name: /alpha-svc/ }).check();
  await page.getByRole("checkbox", { name: /beta-web/ }).check();
  await page.keyboard.press("Escape");
  const pillSays = (await reposPill.innerText().catch(() => "")).replace(/\s+/g, " ");
  const focusBack = await reposPill.evaluate((element) => element === document.activeElement).catch(() => false);
  check(
    "the Repos pill opens the picker and says what was chosen, primary first",
    /alpha-svc \+1/.test(pillSays) && focusBack,
    JSON.stringify({ pillSays, focusBack }),
  );
  // The Model pill offers what the runner lists (the mock lists two), after "default".
  const modelPill = page.getByRole("button", { name: /^Model/ });
  await modelPill.click();
  const modelSelect = page.locator('dialog[aria-label="Model"] select');
  const modelOptions = await modelSelect.evaluate((select) => [...select.options].map((o) => o.value));
  await modelSelect.selectOption("mock-2");
  await page.keyboard.press("Escape");
  check(
    "the Model pill offers the runner's models after its default",
    JSON.stringify(modelOptions) === JSON.stringify(["", "mock-1", "mock-2"]) &&
      (await modelPill.innerText()).includes("mock-2"),
    JSON.stringify(modelOptions),
  );
  // A new session is Autonomous unless Settings say otherwise; this one asks, to answer requests.
  const permissionsPill = page.getByRole("button", { name: /^Permissions/ });
  check("the Permissions pill starts on Autonomous", (await permissionsPill.innerText()).includes("Autonomous"));
  await askFirst(page);
  await phone.shot("composer");
  await page.getByRole("button", { name: /^start$/i }).click();
  await page.waitForURL(/\/s\//, { timeout: 10000 });
  const sessionUrl = page.url();
  const sessionId = sessionUrl.split("/s/")[1].split("/")[0];

  await phone.bodyHas("Allow this?");
  check("a permission request parks the session", (await page.textContent("body")).includes("Waiting"));
  await phone.shot("permission");
  // A process on this machine that is not the paired browser cannot answer it, nor start or steer
  // an agent (GitHub work spec, section 7.1); the paired page below answers with no dialog.
  const byScript = [
    await api("POST", `/sessions/${sessionId}/permissions/any`, { decision: "allow" }, { stranger: true }),
    await api("POST", "/sessions", { prompt: "from a script", repos: [] }, { stranger: true }),
    await api("POST", `/sessions/${sessionId}/messages`, { text: "from a script" }, { stranger: true }),
  ].map((reply) => reply.status);
  check("a script that is not the paired browser makes no agent act", byScript.every((s) => s === 403), byScript.join(","));
  await allow().click();
  // The mock asks once for its command and once for its edit.
  await page.waitForTimeout(600);
  await phone.bodyHas("Allow this?");
  await allow().click();
  await phone.bodyHas("Review");
  await page.waitForTimeout(300);
  const first = await page.locator(TRANSCRIPT).innerText();
  check("the transcript shows the prompt", first.includes("Add a health check endpoint"));

  const detail = (await api("GET", `/sessions/${sessionId}`)).body;
  check(
    "the lead runs on the model chosen in the composer",
    detail.agents[0]?.model === "mock-2",
    JSON.stringify(detail.agents.map((agent) => agent.model)),
  );
  check(
    "both repos are attached, each on the session branch",
    detail.repos.length === 2 && detail.repos.every((r) => r.branch && r.branch.startsWith("calin/")),
    JSON.stringify(detail.repos.map((r) => [r.name, r.mode, r.primary])),
  );

  await page.reload();
  await phone.bodyHas("Review");
  await page.waitForTimeout(500);
  const reloaded = await page.locator(TRANSCRIPT).innerText();
  check("the transcript is identical after a reload", first === reloaded, `(${first.length} vs ${reloaded.length} chars)`);

  // ---- Changes: grouped by repo, with a diff.
  await tab(/changes/i).click();
  await phone.bodyHas("calin-mock-notes.md", 15000);
  const changesText = await page.textContent("body");
  check("changes are grouped by repo", changesText.includes("alpha-svc") && changesText.includes("beta-web"));
  await phone.shot("changes");
  await page.locator('[aria-label="Changed files"]').getByText("calin-mock-notes.md").click();
  await page.waitForSelector('[aria-label="Diff"] .cm-content', { timeout: 15000 });
  await page.waitForFunction(
    () => document.querySelector('[aria-label="Diff"]')?.textContent.includes("turn 1"),
    null,
    { timeout: 10000 },
  );
  check("the diff shows what the agent wrote", true);
  await phone.shot("diff");

  // ---- Files: open, edit, save.
  await tab(/files/i).click();
  await page.waitForSelector('[aria-label="File tree"]', { timeout: 15000 });
  await page.getByRole("treeitem", { name: /README\.md/ }).first().click();
  await page.waitForSelector('[aria-label="Editor"] .cm-content', { timeout: 15000 });
  await page.waitForFunction(
    () => document.querySelector('[aria-label="Editor"]')?.textContent.includes("alpha service"),
    null,
    { timeout: 10000 },
  );
  await page.locator('[aria-label="Editor"] .cm-content').click();
  await page.keyboard.press("Control+End");
  await page.keyboard.type("Edited in the browser.");
  await page.keyboard.press("Control+s");
  const primary = detail.repos.find((r) => r.primary);
  let saved = false;
  for (let i = 0; i < 30 && !saved; i++) {
    const file = await api("GET", `/sessions/${sessionId}/repos/${primary.id}/file?path=README.md`);
    saved = file.body.text.includes("Edited in the browser.");
    if (!saved) await page.waitForTimeout(200);
  }
  check("a save from the editor reaches the worktree", saved);
  await phone.shot("editor");

  // ---- Terminal: a real shell in the worktree.
  const clicked = Date.now();
  await tab(/terminal/i).click();
  // With several repos the panel asks where to start; the primary repo is preselected.
  const startButton = page.getByRole("button", { name: /^start$/i });
  await startButton.waitFor();
  const panelMs = Date.now() - clicked;
  await startButton.click();
  const started = Date.now();
  await page.waitForFunction(() => document.querySelector(".xterm-rows")?.textContent.trim(), null, { timeout: 15000 });
  const promptMs = Date.now() - started;
  // Generous budgets: a slow machine must not flake, a regression to seconds must fail.
  check(
    "the terminal answers the click at once and prints a prompt soon after",
    panelMs < 1500 && promptMs < 4000,
    `${panelMs} ms to the panel, ${promptMs} ms to the prompt`,
  );
  await page.locator(".xterm").first().click();
  await page.waitForTimeout(800);
  await page.keyboard.type("echo calin-$((6*7)) && pwd\n");
  const printed = await page
    .waitForFunction(() => document.querySelector(".xterm")?.textContent.includes("calin-42"), null, { timeout: 15000 })
    .then(() => true, () => false);
  check("the terminal runs a command", printed);
  const inWorktree = await page.evaluate(() => document.querySelector(".xterm")?.textContent.includes("alpha-svc/.worktrees/"));
  check("the shell starts in the repo's worktree", inWorktree);
  await phone.shot("terminal");

  // ---- Panels keep their state.
  await tab(/files/i).click();
  const kept = await page.evaluate(() =>
    document.querySelector('[aria-label="Editor"]')?.textContent.includes("Edited in the browser."),
  );
  check("the editor keeps its file across panel switches", kept);
  await tab(/terminal/i).click();
  const alive = await page.evaluate(() => document.querySelector(".xterm")?.textContent.includes("calin-42"));
  check("the terminal keeps its shell across panel switches", alive);

  // ---- A second turn with a denied request.
  await tab(/transcript/i).click();
  await page.fill(MESSAGE, "Also add a readiness probe.");
  await page.keyboard.press("Control+Enter");
  await phone.bodyHas("Allow this?");
  await page.getByRole("button", { name: /^deny$/i }).click();
  await page.getByRole("button", { name: /confirm deny/i }).click();
  await page.waitForTimeout(600);
  await phone.bodyHas("Allow this?");
  await allow().click();
  await phone.bodyHas("Review");
  await page.waitForTimeout(300);
  const second = await page.locator(TRANSCRIPT).innerText();
  check("a second turn is appended", second.includes("Also add a readiness probe."));
  check("the denied request is shown as denied", /denied/i.test(second));

  // ---- Stop, with a request still open.
  await page.goto(`${base}/`);
  await page.fill(PROMPT, "Refactor the billing module");
  await askFirst(page);
  await page.focus(PROMPT);
  await page.keyboard.press("Control+Enter");
  await page.waitForURL(/\/s\//);
  await phone.bodyHas("Allow this?");
  await page.getByRole("button", { name: /^stop$/i }).click();
  await phone.bodyHas("Cancelled", 10000);
  check("stop cancels the session", true);
  const stillAsking = await page.getByRole("button", { name: /^allow$/i }).count();
  check("an unanswered request is closed with the session", stillAsking === 0);

  const overflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth);
  check("no horizontal overflow on a phone", !overflow);
  check("the phone console is clean", phone.errors.length === 0, JSON.stringify(phone.errors).slice(0, 300));

  // ---- The same session on a desktop: list, transcript and the panel side by side.
  const desktop = await open(DESKTOP, "desktop");
  current = desktop;
  page = desktop.page;
  await page.goto(`${base}/`);
  const listed = await page
    .waitForFunction(() => document.querySelectorAll("a[href^='/s/']").length >= 2, null, { timeout: 10000 })
    .then(() => true, () => false);
  check("the list shows both sessions", listed);
  const rowChips = await page
    .locator(`a[href="/s/${sessionId}"] [data-part="repo-chip"]`)
    .allInnerTexts()
    .catch(() => []);
  check(
    "the session's row shows the repos it touched, the primary one first",
    rowChips.join(",") === "alpha-svc,beta-web",
    JSON.stringify(rowChips),
  );
  const rowRunner = await page
    .locator(`a[href="/s/${sessionId}"] [data-part="runner"]`)
    .innerText()
    .catch(() => "");
  check("the session's row names its runner and model", rowRunner === "mock · mock-2", JSON.stringify(rowRunner));
  await page.goto(`${sessionUrl.replace(/\/(changes|files|terminal)$/, "")}/changes`);
  await desktop.bodyHas("calin-mock-notes.md", 15000);
  const headerRunner = await page.locator('header [data-part="runner"]').first().innerText().catch(() => "");
  check("the session header names its runner and model", headerRunner === "mock · mock-2", JSON.stringify(headerRunner));
  await page.locator('[aria-label="Changed files"]').getByText("calin-mock-notes.md").click();
  await page.waitForSelector('[aria-label="Diff"] .cm-content', { timeout: 15000 });
  const sideBySide = await page.evaluate(
    () => Boolean(document.querySelector('[aria-label="Transcript"]')) && Boolean(document.querySelector('[aria-label="Diff"]')),
  ).catch(() => false);
  check("transcript and diff are visible together on a desktop", sideBySide);
  // The repo strip scopes the panels: beta-web changed nothing, alpha-svc has the notes.
  const strip = page.getByRole("group", { name: "Repos of this session" });
  await strip.getByRole("button", { name: /^beta-web/ }).click();
  await page.waitForURL(/\?repo=beta-web$/, { timeout: 5000 }).catch(() => {});
  const scopedText = await page.locator('[aria-label="Changed files"]').innerText().catch(() => "");
  check(
    "choosing a repo in the strip scopes Changes to it, in the address",
    page.url().endsWith("/changes?repo=beta-web") && /No changes in beta-web/.test(scopedText) && !scopedText.includes("calin-mock-notes.md"),
    `${page.url()} ${JSON.stringify(scopedText.slice(0, 120))}`,
  );
  await strip.getByRole("button", { name: /^All repos/ }).click();
  await desktop.bodyHas("calin-mock-notes.md", 5000);
  // The sidebar folds to a rail of icons from its button, and back with Ctrl+B.
  const sidebar = page.locator('aside[aria-label="Sidebar"]');
  await sidebar.getByRole("button", { name: /^Fold the sidebar/ }).click();
  const railed = await sidebar.getByRole("link", { name: "New session" }).isVisible().catch(() => false);
  const sessionsHidden = (await sidebar.locator('nav[aria-label="Sessions"]').count()) === 0;
  const railWidth = await sidebar.evaluate((element) => element.getBoundingClientRect().width).catch(() => 0);
  // On the rail the logo sits on the icons' axis, in a box of their size.
  const railAxis = await sidebar.evaluate((aside) => {
    const centre = (el) => {
      const r = el.getBoundingClientRect();
      return { x: r.x + r.width / 2, w: r.width, h: r.height };
    };
    const brand = aside.querySelector('a[href="/"]:has(img)');
    const page = aside.querySelector('[role="group"][aria-label="Pages"] a');
    return { logo: centre(brand.querySelector("img")), box: centre(brand), icon: centre(page.querySelector("svg")), link: centre(page) };
  });
  check(
    "the folded sidebar's logo is centred on the icons' axis, in a box of their size",
    Math.abs(railAxis.logo.x - railAxis.icon.x) < 1 && Math.abs(railAxis.box.h - railAxis.link.h) < 1,
    JSON.stringify(railAxis),
  );
  await page.locator('[aria-label="Transcript"]').first().click({ position: { x: 5, y: 5 } }).catch(() => {});
  await page.keyboard.press("Control+b");
  const unfolded = await sidebar.locator('nav[aria-label="Sessions"]').isVisible().catch(() => false);
  check(
    "the sidebar folds to a rail of icons and comes back with Ctrl+B",
    railed && sessionsHidden && railWidth > 0 && railWidth < 80 && unfolded,
    JSON.stringify({ railed, sessionsHidden, railWidth, unfolded }),
  );
  await desktop.shot("changes");

  // ---- M3: the session graph and timeline, from the real server's data.
  await page.getByRole("tab", { name: /^graph/i }).first().click();
  await page.waitForSelector('[aria-label="Session graph"]', { timeout: 15000 });
  await page.waitForFunction(
    () => /explorer/i.test(document.querySelector('[aria-label="Session graph"]')?.textContent ?? ""),
    null,
    { timeout: 15000 },
  );
  // The graph is SVG, so read its text content rather than innerText.
  const graphText = await page.locator('[aria-label="Session graph"]').first().evaluate((el) => el.textContent ?? "");
  check("the graph shows you, the lead and its subagent", /you/i.test(graphText) && /lead/i.test(graphText) && /explorer/i.test(graphText));
  check("the graph shows the repos", graphText.includes("alpha-svc") && graphText.includes("beta-web"));
  const graph = (await api("GET", `/sessions/${sessionId}/graph`)).body;
  check(
    "the server reports who changed which repo",
    graph.edges.some((e) => e.kind === "changed") && graph.edges.some((e) => e.kind === "spawned"),
    JSON.stringify(graph.edges.map((e) => [e.kind, e.count])),
  );
  await page.waitForTimeout(600);
  await desktop.shot("graph");
  await page.getByRole("group", { name: "View" }).getByRole("button", { name: "Timeline" }).click().catch(() =>
    page.getByRole("button", { name: "Timeline" }).first().click(),
  );
  await page.waitForSelector('[aria-label="Timeline"]', { timeout: 15000 });
  await page.waitForTimeout(600);
  // Lane labels are HTML beside the drawing, so look at the page text.
  const timelineText = await page.evaluate(() => document.body.innerText);
  check("the timeline has a lane per agent", /lead · /i.test(timelineText) && /Waiting for you/.test(timelineText));
  await desktop.shot("timeline");
  check("the desktop console is clean", desktop.errors.length === 0, JSON.stringify(desktop.errors).slice(0, 300));

  // ---- M2: a home repo that declares the others, attach mid-session, ship.
  const home = await repo(
    "home-base",
    {
      // delta-web's setup takes as long as `setup-sleep` says and fails while `break-setup` exists:
      // the worktrees section below watches it run, fail and pass on Retry.
      ".calin/repos.yaml": `repos:\n  gamma-api: {}\n  delta-web: { setup: ${JSON.stringify(SETUP(env.scratch))} }\nsets:\n  pair: [gamma-api, delta-web]\n`,
      ".calin/workflows/implement.yaml": [
        "version: 1",
        "name: Implement and ship",
        "nodes:",
        "  - { id: start, type: start }",
        '  - { id: implement, type: agent, prompt: "{{task}}" }',
        '  - { id: tests, type: check, command: "true" }',
        "  - { id: retry, type: loop, max: 2 }",
        '  - { id: fix, type: agent, prompt: "Fix the checks: {{nodes.tests.output}}" }',
        '  - { id: gate, type: gate, message: "Open pull requests?" }',
        "  - { id: ship, type: ship }",
        "  - { id: ok, type: end }",
        "edges:",
        "  - { from: start, to: implement }",
        "  - { from: implement.done, to: tests }",
        "  - { from: tests.pass, to: gate }",
        "  - { from: tests.fail, to: retry }",
        "  - { from: retry.repeat, to: fix }",
        "  - { from: fix.done, to: tests }",
        "  - { from: gate.approve, to: ship }",
        "  - { from: ship.done, to: ok }",
        "",
      ].join("\n"),
      // The starter `calin home init` writes, as it is.
      ".calin/workflows/cross-review.yaml": readFileSync(
        new URL("../crates/calin-core/src/home_init/files/cross-review.yaml", import.meta.url),
        "utf8",
      ),
      "README.md": "# home\n",
    },
    { under: "code" },
  );
  await repo("gamma-api", { "README.md": "# gamma api\n" }, { under: "code" });
  await repo("delta-web", { "README.md": "# delta web\n" }, { under: "code" });

  const m2 = await open(PHONE, "m2");
  current = m2;
  page = m2.page;
  await page.goto(`${base}/settings`);
  await page.waitForSelector('[aria-label="Settings"]');
  await page.fill('input[placeholder="/home/you/code/home"]', home.path);
  await page.fill('input[placeholder="/home/you/code"]', `${env.scratch}/code`);
  await page.keyboard.press("Enter");
  // From here on, sessions that name no mode ask: what the rest of this scenario answers.
  await page.getByRole("group", { name: "Default permissions" }).getByRole("radio", { name: /^Ask/ }).check();
  await page.getByRole("button", { name: /^save/i }).click();
  let catalog = [];
  for (let i = 0; i < 40; i++) {
    catalog = (await api("GET", "/repos")).body;
    if (catalog.filter((r) => r.declared && r.available).length === 2) break;
    await page.waitForTimeout(250);
  }
  check(
    "the home repo's declared repos are found on disk",
    catalog.some((r) => r.home) && catalog.filter((r) => r.declared && r.available).length === 2,
    JSON.stringify(catalog.map((r) => [r.name, r.home, r.declared, r.available])),
  );
  await m2.shot("settings");

  // ---- The theme: chosen in Settings, applied at once, kept across a reload.
  const shown = () =>
    page.evaluate(() => [document.documentElement.dataset.theme, getComputedStyle(document.documentElement).backgroundColor]);
  await page.emulateMedia({ colorScheme: "light" });
  const [, lightBackground] = await shown();
  await page.getByRole("radio", { name: "Dark" }).check();
  const chosen = await shown();
  check("choosing Dark darkens the page at once", chosen[0] === "dark" && chosen[1] !== lightBackground, JSON.stringify(chosen));
  await page.reload();
  await page.waitForSelector('[aria-label="Settings"]');
  const afterReload = await shown();
  check(
    "the theme choice survives a reload",
    afterReload[0] === "dark" && afterReload[1] === chosen[1] && (await page.getByRole("radio", { name: "Dark" }).isChecked()),
    JSON.stringify(afterReload),
  );
  await page.getByRole("radio", { name: "System" }).check();
  // The system's change reaches the page as an event: wait for it rather than read at once.
  const themeBecomes = (theme) =>
    page
      .waitForFunction((t) => document.documentElement.dataset.theme === t, theme, { timeout: 5000 })
      .then(() => true, () => false);
  await page.emulateMedia({ colorScheme: "dark" });
  const followsDark = await themeBecomes("dark");
  await page.emulateMedia({ colorScheme: "light" });
  const followsLight = await themeBecomes("light");
  check("System follows the device's setting", followsDark && followsLight, `${followsDark} ${followsLight}`);

  await page.goto(`${base}/`);
  await page.waitForSelector(PROMPT);
  await page.fill(PROMPT, "Tidy the notes");
  await page.waitForTimeout(500);
  check(
    "the Permissions pill starts on the default chosen in Settings",
    (await page.getByRole("button", { name: /^Permissions/ }).innerText()).includes("Ask"),
  );
  await m2.shot("composer");
  await page.getByRole("button", { name: /^start$/i }).click();
  await page.waitForURL(/\/s\//, { timeout: 10000 });
  const homeSession = page.url().split("/s/")[1].split("/")[0];
  for (let i = 0; i < 2; i++) {
    await m2.bodyHas("Allow this?");
    await allowOn(page).click();
    await page.waitForTimeout(600);
  }
  await m2.bodyHas("Review");
  let homeDetail = (await api("GET", `/sessions/${homeSession}`)).body;
  check(
    "a new session starts in the home repo, edited in place",
    homeDetail.repos.length === 1 && homeDetail.repos[0].name === "home-base" && homeDetail.repos[0].mode === "live",
    JSON.stringify(homeDetail.repos.map((r) => [r.name, r.mode, r.primary])),
  );

  const attached = await api("POST", `/sessions/${homeSession}/repos`, {
    repo_id: catalog.find((r) => r.name === "gamma-api").id,
  });
  check("a repo can be attached to a running session", attached.status === 201, JSON.stringify(attached.body).slice(0, 120));
  await m2.bodyHas("gamma-api", 10000);
  check("the transcript says who attached it", /attached by you/i.test(await page.locator(TRANSCRIPT).innerText()));

  // Change something in the attached worktree, then ship.
  const written = await api("PUT", `/sessions/${homeSession}/repos/${attached.body.id}/file?path=NOTES.md`, {
    text: "shipped from e2e\n",
  });
  check("a file can be created in the attached repo", written.status === 200);
  await page.getByRole("tab", { name: /changes/i }).first().click();
  await m2.bodyHas("NOTES.md", 15000);
  await page.getByRole("button", { name: /open pull requests/i }).first().click();
  await page.getByRole("button", { name: /^ship$/i }).click();
  await m2.bodyHas("Shipping", 20000);
  await page.waitForTimeout(500);
  homeDetail = (await api("GET", `/sessions/${homeSession}`)).body;
  check(
    "shipping opens one pull request for the changed worktree only",
    homeDetail.pull_requests.length === 1 && homeDetail.pull_requests[0].url.includes("example.invalid/gamma-api"),
    JSON.stringify(homeDetail.pull_requests.map((p) => [p.url, p.state])),
  );
  check("the pull request is shown", (await page.textContent("body")).includes("#1"));
  await m2.shot("shipping");
  check("the M2 console is clean", m2.errors.length === 0, JSON.stringify(m2.errors).slice(0, 300));

  // ---- M4: a workflow run with a check, a gate and a ship step.
  const workflows = (await api("GET", "/workflows")).body;
  check(
    "the home repo's workflow is listed and valid",
    workflows.some((w) => w.id === "implement" && w.graph && !w.problem) && workflows[0].id === "quick",
    JSON.stringify(workflows.map((w) => [w.id, w.problem])),
  );
  const flow = await api("POST", "/sessions", {
    prompt: "Add a changelog entry",
    workflow: "implement",
    permission_mode: "autonomous",
    repos: [{ repo_id: catalog.find((r) => r.name === "delta-web").id }],
  });
  check("a session can be started with a workflow", flow.status === 201, JSON.stringify(flow.body).slice(0, 120));
  const flowId = flow.body.session.id;
  const m4 = await open(DESKTOP, "m4");
  current = m4;
  page = m4.page;
  await page.goto(`${base}/s/${flowId}`);
  await page.waitForSelector('[aria-label="Workflow gate"]', { timeout: 30000 });
  check("the run stops at its gate and the session waits", (await page.textContent("body")).includes("Open pull requests?"));
  await page.getByRole("tab", { name: /^graph/i }).first().click();
  await page.waitForSelector('[aria-label="Workflow graph"]', { timeout: 15000 });
  await page.waitForTimeout(700);
  await m4.shot("workflow-at-gate");
  await page.getByLabel("Comment (optional)").fill("ship it");
  await page.getByRole("button", { name: /^approve$/i }).click();
  await m4.bodyHas("Shipping", 30000);
  await page.waitForTimeout(700);
  const run = (await api("GET", `/sessions/${flowId}/workflow`)).body;
  check(
    "the run went implement, tests, gate, ship and succeeded",
    run.status === "success" && ["implement", "tests", "gate", "ship"].every((id) => run.nodes.find((n) => n.id === id)?.state === "finished"),
    JSON.stringify(run.nodes.map((n) => [n.id, n.state, n.last_port])),
  );
  check("the loop it never needed stayed idle", run.nodes.find((n) => n.id === "retry")?.state === "idle");
  const flowDetail = (await api("GET", `/sessions/${flowId}`)).body;
  check("the ship step opened a pull request", flowDetail.pull_requests.length === 1);
  await m4.shot("workflow-done");

  // ---- Cross-review: one runner implements, the other reviews, a check decides. In dry run
  // both runners are the mock, which also plays the reviewer and approves.
  const cross = await api("POST", "/sessions", {
    prompt: "Add a changelog entry",
    workflow: "cross-review",
    permission_mode: "autonomous",
    repos: [{ repo_id: catalog.find((r) => r.name === "delta-web").id }],
  });
  const crossId = cross.body.session.id;
  await page.goto(`${base}/s/${crossId}`);
  await m4.bodyHas("Handed over to codex", 30000);
  let crossRun = (await api("GET", `/sessions/${crossId}/workflow`)).body;
  for (let tries = 0; crossRun.status === "running" && tries < 60; tries += 1) {
    await page.waitForTimeout(500);
    crossRun = (await api("GET", `/sessions/${crossId}/workflow`)).body;
  }
  const reviewNode = crossRun.nodes.find((n) => n.id === "review");
  check(
    "cross-review: implemented, handed to the other runner, approved, checked, done",
    crossRun.status === "success" && reviewNode?.last_port === "approve" &&
      crossRun.nodes.find((n) => n.id === "checks")?.state === "finished",
    JSON.stringify(crossRun.nodes.map((n) => [n.id, n.state, n.last_port])),
  );
  const crossAgents = (await api("GET", `/sessions/${crossId}`)).body.agents.filter((a) => a.role === "lead");
  check(
    "the reviewer is a new lead in the same session, the implementer is done",
    crossAgents.length === 2 && crossAgents[0].status === "done",
    JSON.stringify(crossAgents.map((a) => [a.runner, a.model, a.status])),
  );
  await m4.shot("cross-review");
  check("the M4 console is clean", m4.errors.length === 0, JSON.stringify(m4.errors).slice(0, 300));

  // ---- M6: usage, starting from an issue, automations.
  const m6 = await open(DESKTOP, "m6");
  current = m6;
  page = m6.page;
  await page.goto(`${base}/usage`);
  await m6.bodyHas("By day", 15000);
  const usage = (await api("GET", "/usage?by=session")).body;
  check(
    "usage adds up what the sessions of this run cost",
    usage.totals.cost_usd > 0 && usage.totals.sessions >= 3 && usage.rows.length >= 3,
    JSON.stringify(usage.totals),
  );
  check("the usage page shows the plan's limit window", /5-hour window/i.test(await page.textContent("body")));
  await page.waitForTimeout(400);
  await m6.shot("usage");

  await page.goto(`${base}/`);
  await page.waitForSelector(PROMPT);
  await page.getByText("Issues", { exact: true }).first().click();
  const sample = page.getByRole("button", { name: /sample issue/i }).first();
  await sample.waitFor({ timeout: 15000 });
  await sample.click();
  await page.getByRole("button", { name: /^remove issue #/i }).waitFor({ timeout: 10000 });
  await m6.shot("issue-picked");
  await page.getByRole("button", { name: /^start$/i }).click();
  await page.waitForURL(/\/s\//, { timeout: 10000 });
  const issueSession = page.url().split("/s/")[1].split("/")[0];
  const fromIssue = (await api("GET", `/sessions/${issueSession}`)).body.session;
  check("a session started from an issue remembers it", Boolean(fromIssue.issue?.number), JSON.stringify(fromIssue.issue));
  const chip = await page
    .getByText(`#${fromIssue.issue?.number}`, { exact: false })
    .first()
    .waitFor({ timeout: 10000 })
    .then(() => true, () => false);
  check("the session page shows the issue", chip);

  // Links: a pull request nobody opened from Calin, linked by hand.
  const linkRepo = fromIssue.issue.repo_id;
  const linked = await api("POST", `/sessions/${issueSession}/links`, {
    repo_id: linkRepo,
    kind: "pull_request",
    number: 5,
  });
  check("a pull request can be linked to a session by hand", linked.status === 201 && linked.body.origin === "user", JSON.stringify(linked.body).slice(0, 160));
  const twice = await api("POST", `/sessions/${issueSession}/links`, { repo_id: linkRepo, kind: "pull_request", number: 5 });
  check("linking it twice is a conflict", twice.status === 409);
  const sessionLinks = (await api("GET", `/links?session=${issueSession}`)).body;
  check(
    "the session's links are its issue, then the pull request",
    sessionLinks.map((l) => `${l.kind}:${l.origin}`).join(",") === "issue:started_from,pull_request:user",
    JSON.stringify(sessionLinks.map((l) => [l.kind, l.number, l.origin])),
  );
  const linkChip = await page
    .getByRole("link", { name: /linked pull request #5/i })
    .waitFor({ timeout: 10000 })
    .then(() => true, () => false);
  check("the session page shows the linked pull request", linkChip);
  const unlinked = await api("DELETE", `/sessions/${issueSession}/links?repo_id=${linkRepo}&kind=pull_request&number=5`);
  check("a link made by hand can be removed", unlinked.status === 204);
  await api("POST", `/sessions/${issueSession}/stop`);

  const created = await api("POST", "/automations", {
    name: "Nightly tidy",
    enabled: false,
    trigger: { kind: "schedule", cron: "0 3 * * *" },
    session: { prompt: "Tidy the notes for {{date}}", permission_mode: "autonomous", repos: [] },
  });
  check("an automation can be saved", created.status === 201 && /03:00/.test(created.body.trigger_text), JSON.stringify(created.body).slice(0, 160));
  const refused = await api("POST", "/automations", {
    name: "Asks",
    enabled: false,
    trigger: { kind: "schedule", cron: "0 3 * * *" },
    session: { prompt: "x", permission_mode: "ask", repos: [] },
  });
  check("an automation that would stop to ask is refused", refused.status === 400);
  await page.goto(`${base}/automations`);
  await m6.bodyHas("Nightly tidy", 15000);
  await page.getByRole("link", { name: /nightly tidy/i }).first().click();
  await page.getByRole("button", { name: /^run now$/i }).click();
  await page.getByRole("link", { name: /open the started session/i }).waitFor({ timeout: 20000 });
  await m6.shot("automation-run");
  await page.getByRole("link", { name: /open the started session/i }).click();
  await m6.bodyHas("Review", 30000);
  const runs = (await api("GET", `/automations/${created.body.id}/runs`)).body;
  check("running it now starts a session and records the run", runs.length === 1 && runs[0].outcome === "started" && runs[0].cause === "manual");
  check("the M6 console is clean", m6.errors.filter((e) => !/409|400|Failed to load resource/.test(e)).length === 0, JSON.stringify(m6.errors).slice(0, 300));

  // ---- GitHub work: every repo's pull requests, issues and runs, and one pull request in full.
  const work = await open(DESKTOP, "work");
  current = work;
  page = work.page;
  await page.goto(`${base}/work`);
  await page.locator('[data-part="pull-request"]').first().waitFor({ timeout: 15000 });
  const pullsText = await page.locator("main").innerText();
  check("the Work page lists pull requests Calin did not open", pullsText.includes("Sample pull request: bump the dependencies"));
  check(
    "a pull request a session opened names that session",
    (await page.locator('[data-part="pull-request"] [data-part="sessions"] a').count()) > 0,
  );
  await page.waitForTimeout(300);
  await work.shot("work-pulls");
  await page.getByRole("tab", { name: "CI" }).click();
  await page.locator('[data-part="run"]').first().waitFor({ timeout: 15000 });
  check("CI runs say which one failed", (await page.locator("main").innerText()).includes("Failed"));
  await work.shot("work-ci");
  await page.getByRole("tab", { name: "Issues" }).click();
  await page.locator('[data-part="issue"]').first().waitFor({ timeout: 15000 });
  check(
    "the issue a session started from names that session",
    (await page.locator('[data-part="issue"] [data-part="sessions"] a').count()) > 0,
  );
  // A session row's pull request chip: resting on it opens its card; an entry leads to the Work page.
  const rowChip = page.locator(`li:has(> div > a[href="/s/${homeSession}"]) > div button:has([data-part="pulls-chip"])`);
  check("a session row that shipped names its pull requests on a chip", (await rowChip.getAttribute("aria-label")) === "1 pull request, 1 draft");
  await rowChip.hover();
  const pullCard = page.locator('[data-part="pull-entries"]');
  await pullCard.waitFor({ timeout: 10000 });
  check("a card opened by the pointer leaves the focus where it was", await page.evaluate(() => !document.activeElement?.closest("dialog")));
  const cardText = await pullCard.innerText();
  check(
    "the card lists the pull request with its state, repo, number and lines",
    /Draft/.test(cardText) && cardText.includes("sample-org/gamma-api") && cardText.includes("#1") && /\+\d+ −\d+/.test(cardText),
    cardText.replace(/\s+/g, " ").slice(0, 160),
  );
  await work.shot("pull-request-card");
  await pullCard.locator('[data-part="pull-entry"] a').first().click();
  await page.waitForURL(/\/work\/[^/]+\/pull\/1$/, { timeout: 10000 });
  await page.locator("main h1").first().waitFor({ timeout: 15000 });
  check("an entry of the card opens the pull request's Work page", (await page.locator("main").innerText()).includes("#1"));
  await page.goto(`${base}/work/${encodeURIComponent(linkRepo)}/pull/5`);
  await page.locator('[data-part="checks"]').waitFor({ timeout: 15000 });
  const fullText = await page.locator("main").innerText();
  check("a pull request in full has its checks, reviews and comments", /ci \/ test/.test(fullText) && /Comments\s+1/.test(fullText) && /Asked to review/.test(fullText));
  await work.shot("work-pull");

  // Actions: a comment, a reviewer, the merge dialog, failing CI sent to an agent.
  await page.getByLabel("Add a comment").fill("Looks good from Calin's e2e");
  await page.getByRole("button", { name: "Comment", exact: true }).click();
  await work.bodyHas("Looks good from Calin's e2e", 10000);
  check("a comment posted on a pull request shows on it", true);
  await page.getByLabel("Ask for a review from").fill("octocat");
  await page.getByRole("button", { name: "Ask for a review" }).click();
  await work.bodyHas("Asked to review: sample-reviewer, octocat", 10000);
  check("a reviewer asked shows on the pull request", true);
  await page.getByRole("button", { name: "Merge…" }).click();
  const dialog = page.locator('[data-part="merge-dialog"]');
  await dialog.waitFor({ timeout: 5000 });
  check("the merge dialog names the pull request", /#5/.test(await dialog.innerText()) && /bump the dependencies/.test(await dialog.innerText()));
  await work.shot("work-merge-dialog");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  const stillOpen = (await api("GET", `/repos/${linkRepo}/pull-requests/5`)).body.pull_request.state;
  check("cancelling the dialog merges nothing", stillOpen === "open", stillOpen);
  // A script on this machine, even one that types the app's origin, gets no confirmation and merges nothing.
  const headSha = (await api("GET", `/repos/${linkRepo}/pull-requests/5`)).body.head_sha;
  const forged = { origin: base, "content-type": "application/json" };
  const scripted = await fetch(`${base}/api/v1/repos/${linkRepo}/pull-requests/5/merge`, {
    method: "POST",
    headers: forged,
    body: JSON.stringify({ method: "squash", confirm: 5, head_sha: headSha }),
  });
  check("a merge asked by a script, not the web app, is refused", scripted.status === 403, String(scripted.status));
  const askedByScript = await fetch(`${base}/api/v1/confirmations`, {
    method: "POST",
    headers: forged,
    body: JSON.stringify({ action: "merge", repo_id: linkRepo, number: 5, method: "squash", head_sha: headSha }),
  });
  check("a script with a forged origin gets no confirmation", askedByScript.status === 403, String(askedByScript.status));
  await page.getByRole("button", { name: "Send failing CI to the agent" }).click();
  await page.waitForURL(/\/s\//, { timeout: 15000 });
  const ciSession = page.url().split("/s/")[1].split("/")[0];
  const ciDetail = (await api("GET", `/sessions/${ciSession}`)).body;
  check(
    "failing CI starts a session on the pull request's branch with the failed job's log",
    ciDetail.session.prompt.includes("ci / test") && ciDetail.session.prompt.includes("panicked"),
    ciDetail.session.prompt.slice(0, 160),
  );
  await api("POST", `/sessions/${ciSession}/stop`);
  // A session with a worktree in the repo, linked to #6: the after-merge offer is for it.
  const offerSession = (
    await api("POST", "/sessions", { prompt: "Tidy what #6 brings", permission_mode: "autonomous", repos: [{ repo_id: linkRepo }] })
  ).body.session.id;
  for (let i = 0; i < 80 && (await api("GET", `/sessions/${offerSession}`)).body.session.status !== "review"; i++) {
    await new Promise((r) => setTimeout(r, 250));
  }
  await api("POST", `/sessions/${offerSession}/links`, { repo_id: linkRepo, kind: "pull_request", number: 6 });
  // A draft is marked ready, then merged with its confirmation; an issue is closed.
  await page.goto(`${base}/work/${encodeURIComponent(linkRepo)}/pull/6`);
  await page.getByRole("button", { name: "Mark ready for review" }).click();
  await page.getByRole("button", { name: "Merge…" }).click();
  const mergeDialog = page.locator('[data-part="merge-dialog"]');
  await mergeDialog.waitFor({ timeout: 5000 });
  check("the merge dialog preselects a merge commit", await mergeDialog.locator('input[value="merge"]').isChecked());
  await work.shot("merge-dialog");
  await mergeDialog.getByRole("button", { name: /Create a merge commit: #6/ }).click();
  await work.bodyHas("Merged", 10000);
  const sixNow = (await api("GET", `/repos/${linkRepo}/pull-requests/6`)).body.pull_request.state;
  check("a draft marked ready, then merged through its dialog, reads merged", sixNow === "merged", sixNow);
  // Right after the merge, Calin proposes; it does nothing on its own (GitHub work spec, section 3).
  const offer = page.locator('[data-part="after-merge"]');
  await offer.waitFor({ timeout: 15000 });
  const offerText = await offer.innerText();
  check("after a merge, Calin proposes deleting the worktree and archiving the session", /Delete the 1 worktree/.test(offerText) && /Archive the session/.test(offerText), offerText);
  check("a worktree with unsaved work is not ticked, and the offer says why", !(await offer.getByLabel(/Delete the/).isChecked()) && /uncommitted/.test(offerText));
  check("archiving a settled session is ticked", await offer.getByLabel("Archive the session").isChecked());
  check("nothing was done before the click", !(await api("GET", `/sessions/${offerSession}`)).body.session.archived);
  await work.shot("after-merge-offer");
  await offer.getByRole("button", { name: "Do it" }).click();
  await offer.getByText("Archived the session.").waitFor({ timeout: 10000 });
  const offerTrees = (await api("GET", "/worktrees")).body.filter((w) => w.session_id === offerSession);
  check("Do it archives the session and keeps the unticked worktree", (await api("GET", `/sessions/${offerSession}`)).body.session.archived && offerTrees.length === 1);
  await api("POST", `/sessions/${offerSession}/unarchive`);
  await page.goto(`${base}/work/${encodeURIComponent(linkRepo)}/issue/2`);
  await page.getByRole("button", { name: "Close issue" }).click();
  await page.getByRole("button", { name: "Reopen issue" }).waitFor({ timeout: 10000 });
  check("an issue closed from its page reads closed", (await page.locator("main").innerText()).includes("Closed"));
  await work.shot("work-issue");
  await page.goto(`${base}/s/${homeSession}`);
  await page.getByRole("button", { name: /^Pull request #1 of gamma-api/ }).first().click();
  const fullLink = await page
    .getByRole("link", { name: "Checks, reviews and comments" })
    .first()
    .getAttribute("href", { timeout: 5000 })
    .catch(() => null);
  check("the strip's pull request leads to it in full on the Work page", /^\/work\/[^/]+\/pull\/1$/.test(fullLink ?? ""), String(fullLink));
  await page.keyboard.press("Escape");
  // Live state: session rows name their pull requests, Refresh reads again, the interval is a setting.
  const sideChips = await page
    .getByRole("navigation", { name: "Sessions" })
    .locator('button:has([data-part="pulls-chip"])')
    .evaluateAll((chips) => chips.map((chip) => chip.getAttribute("aria-label")));
  check("a session row says its pull requests' state", sideChips.includes("1 pull request, 1 draft"), JSON.stringify(sideChips));
  await page.goto(`${base}/work`);
  await page.locator('[data-part="pull-request"]').first().waitFor({ timeout: 15000 });
  const freshly = page.waitForRequest((request) => request.url().includes("fresh=true"), { timeout: 10000 });
  await page.getByRole("button", { name: "Refresh" }).click();
  check("Refresh asks GitHub again", await freshly.then(() => true, () => false));
  check("the page says when GitHub last answered", /updated just now/.test(await page.locator("main").innerText()));
  await page.goto(`${base}/settings`);
  const refreshField = page.getByLabel("GitHub refresh, in minutes");
  await refreshField.waitFor({ timeout: 10000 });
  check("the refresh interval is a setting, 5 minutes by default", (await refreshField.inputValue()) === "5");
  // An optional GitHub project: nothing shows until the settings name one.
  check("without a project there is no Project tab", !(await page.goto(`${base}/work`).then(() => page.getByRole("tab", { name: "Project" }).count())));
  const storedSettings = (await api("GET", "/settings")).body;
  const named = await api("PUT", "/settings", { ...storedSettings, github_project: "acme/1" });
  check("a project can be named in the settings", named.status === 200 && named.body.github_project === "acme/1");
  await page.goto(`${base}/work?tab=project`);
  await page.locator('[data-part="project"]').waitFor({ timeout: 15000 });
  const todo = page.getByRole("region", { name: "Todo" });
  const firstCard = todo.locator('[data-part="project-item"]').first();
  const cardTitle = (await firstCard.locator("a").first().innerText()).trim();
  await firstCard.locator("select").selectOption({ label: "Done" });
  await page.getByRole("region", { name: "Done" }).getByText(cardTitle).waitFor({ timeout: 10000 });
  check("a project item moves to another status", true);
  await work.shot("work-project");
  await page.goto(`${base}/work/${encodeURIComponent(linkRepo)}/issue/3`);
  await page.getByRole("button", { name: "Add to project" }).click();
  await page.getByText("In the project").waitFor({ timeout: 10000 });
  const board = (await api("GET", "/project")).body.board;
  check("an issue added from its page joins the project", board.items.some((item) => item.number === 3 && item.repo_id === linkRepo), JSON.stringify(board.items.map((i) => i.number)));

  // An impact report: a read-only session whose last text is the report, shown on the pull request.
  await page.goto(`${base}/work/${encodeURIComponent(linkRepo)}/pull/7`);
  await page.getByRole("button", { name: "Impact report", exact: true }).click();
  await page.waitForURL(/\/s\//, { timeout: 15000 });
  const impactSession = page.url().split("/s/")[1].split("/")[0];
  await work.bodyHas("Review", 30000);
  const impactDetail = (await api("GET", `/sessions/${impactSession}`)).body;
  check("an impact report session has the repo read only", impactDetail.repos[0]?.mode === "read", JSON.stringify(impactDetail.repos.map((r) => r.mode)));
  await page.goto(`${base}/work/${encodeURIComponent(linkRepo)}/pull/7`);
  const panel = page.locator('[data-part="impact-report"]').first();
  await panel.getByText("What to test.").waitFor({ timeout: 15000 });
  check("the report shows on the pull request's page", true);
  await work.shot("work-impact");
  await panel.getByRole("button", { name: "Post as a comment" }).click();
  await panel.getByText("Posted on the pull request").waitFor({ timeout: 10000 });
  const sevenComments = (await api("GET", `/repos/${linkRepo}/pull-requests/7`)).body.comments;
  check("posting the report puts it in the pull request's comments", sevenComments.some((c) => c.body.includes("Impact report")));
  check("the Work console is clean", work.errors.length === 0, JSON.stringify(work.errors).slice(0, 300));
  const workPhone = await open(PHONE, "work-phone");
  current = workPhone;
  await workPhone.page.goto(`${base}/work`);
  await workPhone.page.locator('[data-part="pull-request"]').first().waitFor({ timeout: 15000 });
  check("the phone's bar leads to Work", (await workPhone.page.getByRole("navigation", { name: "Pages" }).innerText()).includes("Work"));
  await workPhone.shot("work-pulls");
  page = work.page;
  current = work;

  // ---- Linking by hand: from a session's page, and from an issue's page; rows show the issues.
  current = work;
  page = work.page;
  await page.goto(`${base}/s/${issueSession}`);
  await page.getByRole("button", { name: /^Links: \d+$/ }).click();
  const linksSheet = page.locator('[data-part="session-links"]');
  await linksSheet.waitFor({ timeout: 5000 });
  await linksSheet.getByLabel("Repo").selectOption(linkRepo);
  await linksSheet.getByLabel("Number").fill("#3");
  await linksSheet.getByRole("button", { name: "Link", exact: true }).click();
  await linksSheet.getByText("linked by hand").first().waitFor({ timeout: 10000 });
  await work.shot("session-links");
  const linkedNow = (await api("GET", `/links?session=${issueSession}&kind=issue&number=3`)).body;
  check("an issue is linked by hand from the session's page", linkedNow.length === 1 && linkedNow[0].origin === "user");
  await page.keyboard.press("Escape");
  const rowText = await page.getByRole("navigation", { name: "Sessions" }).innerText();
  check("the session's row names the issue linked by hand", /#3/.test(rowText), rowText.slice(0, 200));
  const stripIssue = await page.locator('[data-part="strip-issue"]').allInnerTexts();
  check("the repo strip names the linked issues", stripIssue.some((text) => text.includes("#3")), JSON.stringify(stripIssue));
  await page.goto(`${base}/work/${encodeURIComponent(linkRepo)}/issue/3`);
  const itemSessions = page.locator('[data-part="item-sessions"]');
  await itemSessions.getByText("linked by hand").waitFor({ timeout: 10000 });
  await itemSessions.getByRole("button", { name: /^Unlink the session/ }).click();
  await itemSessions.getByText("No session is linked to it.").waitFor({ timeout: 10000 });
  check("a link made by hand is undone from the issue's page", (await api("GET", `/links?session=${issueSession}&kind=issue&number=3`)).body.length === 0);
  await itemSessions.getByRole("button", { name: "Link to a session…" }).click();
  const linkForm = page.locator('form[aria-label="Link to a session"]');
  await linkForm.getByRole("button", { name: "Link", exact: true }).click();
  await itemSessions.getByText("linked by hand").waitFor({ timeout: 10000 });
  await work.shot("item-sessions");
  check("an issue is linked to a session from its page", (await api("GET", `/links?repo=${linkRepo}&kind=issue&number=3`)).body.length === 1);

  // A pull request linked by hand joins the session row's chip and its card; unlinking takes it off.
  await page.goto(`${base}/s/${homeSession}`);
  const homeChip = page
    .getByRole("navigation", { name: "Sessions" })
    .locator(`li:has(> div > a[href="/s/${homeSession}"]) > div button:has([data-part="pulls-chip"])`);
  const chipLabel = () => homeChip.getAttribute("aria-label", { timeout: 5000 }).catch(() => null);
  const chipBefore = await chipLabel();
  const waitForChip = (label) =>
    page
      .waitForFunction(
        ([id, wanted]) =>
          [...document.querySelectorAll('nav[aria-label="Sessions"] li')]
            .find((li) => li.querySelector(`:scope > div > a[href="/s/${id}"]`))
            ?.querySelector('button:has([data-part="pulls-chip"])')
            ?.getAttribute("aria-label") === wanted,
        [homeSession, label],
        { timeout: 10000 },
      )
      .then(() => true, () => false);
  await page.getByRole("button", { name: /^Links: \d+$|^Link an issue or a pull request$/ }).click();
  const homeLinks = page.locator('[data-part="session-links"]');
  await homeLinks.waitFor({ timeout: 5000 });
  await homeLinks.getByLabel("Repo").selectOption(linkRepo);
  await homeLinks.getByRole("radio", { name: "Pull request" }).check();
  await homeLinks.getByLabel("Number").fill("5");
  await homeLinks.getByRole("button", { name: "Link", exact: true }).click();
  await homeLinks.getByText("linked by hand").first().waitFor({ timeout: 10000 });
  await page.keyboard.press("Escape");
  const counted = await waitForChip("2 pull requests, 1 draft, 1 linked");
  check(
    "a pull request linked by hand is counted on the session row's chip",
    chipBefore === "1 pull request, 1 draft" && counted,
    `${chipBefore} -> ${await chipLabel()}`,
  );
  await homeChip.hover();
  const homeCard = page.locator('[data-part="pull-entries"]');
  await homeCard.locator('[data-part="linked"]').first().waitFor({ timeout: 10000 });
  const homeCardText = await homeCard.innerText();
  check(
    "the card lists the linked pull request, marked as linked by hand",
    homeCardText.includes("#5") && homeCardText.includes("linked by hand") && homeCardText.includes("#1"),
    homeCardText.replace(/\s+/g, " ").slice(0, 200),
  );
  await page.mouse.move(700, 10);
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: /^Links: \d+$/ }).click();
  await homeLinks.getByRole("button", { name: /^Unlink Pull request #5/ }).click();
  await homeLinks.getByText("linked by hand").waitFor({ state: "detached", timeout: 10000 });
  await page.keyboard.press("Escape");
  check("unlinking it by hand takes it off the chip", await waitForChip("1 pull request, 1 draft"), String(await chipLabel()));

  // ---- Confirmed actions: a browser that is not paired cannot comment until it pairs with a code.
  const stranger = await open(DESKTOP, "pairing", { paired: false });
  current = stranger;
  page = stranger.page;
  await page.goto(`${base}/settings`);
  await stranger.bodyHas("Not paired");
  await stranger.shot("not-paired");
  await page.goto(`${base}/work/${encodeURIComponent(linkRepo)}/issue/2`);
  await page.getByLabel("Add a comment").fill("from a browser that is not paired");
  await page.getByRole("button", { name: "Comment", exact: true }).click();
  await stranger.bodyHas("not paired", 10000);
  const issueTwo = (await api("GET", `/repos/${linkRepo}/issues/2`)).body;
  check("a browser that is not paired posts nothing", !JSON.stringify(issueTwo).includes("not paired"));
  await work.page.goto(`${base}/settings`);
  await work.page.getByRole("button", { name: "Pair another browser" }).click();
  const code = await work.page.locator('[data-part="pairing-code"]').innerText({ timeout: 10000 });
  await work.shot("pairing-code");
  await page.goto(`${base}/settings`);
  await page.getByLabel("Pairing code").fill(code);
  await page.getByRole("button", { name: "Pair this browser" }).click();
  await stranger.bodyHas("Paired:", 10000);
  check("a browser pairs with a code from a paired one", true);
  await page.goto(`${base}/work/${encodeURIComponent(linkRepo)}/issue/2`);
  await page.getByLabel("Add a comment").fill("now paired");
  await page.getByRole("button", { name: "Comment", exact: true }).click();
  await stranger.bodyHas("now paired", 10000);
  check("once paired, it comments", true);

  // ---- Orchestration, with the mock following directives in the prompt.
  const demo = await api("POST", "/sessions", {
    prompt: "Ship the health check demo: orchestrate demo: note",
    permission_mode: "autonomous",
    repos: [],
  });
  const leadId = demo.body.session.id;
  let tree = [];
  for (let i = 0; i < 80; i++) {
    tree = (await api("GET", "/sessions")).body.filter((x) => x.root_session_id === leadId);
    if (tree.length === 3 && tree.every((x) => x.status === "review")) break;
    await new Promise((r) => setTimeout(r, 250));
  }
  check(
    "a lead dispatches two child sessions and all three come to rest",
    tree.length === 3 && tree.every((x) => x.status === "review"),
    JSON.stringify(tree.map((x) => [x.title, x.status])),
  );
  const demoGraph = (await api("GET", `/sessions/${leadId}/graph`)).body;
  const kinds = (kind) => demoGraph.edges.filter((e) => e.kind === kind).length;
  check(
    "the graph has both dispatches, both reports and the notes",
    kinds("dispatched") === 2 && kinds("report") === 2 && kinds("message") >= 2,
    JSON.stringify(demoGraph.edges.map((e) => [e.kind, e.count])),
  );
  const orch = await open(DESKTOP, "orchestration");
  current = orch;
  page = orch.page;
  await page.goto(`${base}/s/${leadId}/graph`);
  await page.waitForSelector('[aria-label="Session graph"]', { timeout: 15000 });
  await page.waitForFunction(
    () => /part B/.test(document.querySelector('[aria-label="Session graph"]')?.textContent ?? ""),
    null,
    { timeout: 15000 },
  );
  check("the session list nests the children under the lead", (await page.locator("a[href^='/s/']").allInnerTexts()).some((t) => /part A/.test(t)));
  const partB = (await api("GET", "/sessions")).body.find((one) => / part B$/.test(one.title));
  check("a child dispatched on a model of its own runs on it", partB?.model === "mock-2", JSON.stringify(partB && [partB.runner, partB.model]));
  await page.waitForTimeout(800);
  await orch.shot("graph");
  await page.getByRole("group", { name: "View" }).getByRole("button", { name: "Timeline" }).click();
  await page.waitForTimeout(600);
  await orch.shot("timeline");

  // A question from the agent, answered in the page.
  const asking = await api("POST", "/sessions", { prompt: "Which database? demo: ask", permission_mode: "autonomous", repos: [] });
  await page.goto(`${base}/s/${asking.body.session.id}`);
  const question = page.getByRole("region", { name: "Question from the agent" });
  await question.waitFor({ timeout: 20000 });
  check("a question parks the session", (await page.textContent("body")).includes("Waiting"));
  await orch.shot("question");
  await question.getByRole("group", { name: "Suggested answers" }).getByRole("button").first().click();
  await orch.bodyHas("You answered", 20000);
  await orch.bodyHas("Review", 20000);
  check("the answer reaches the agent and the session moves on", true);
  check("the orchestration console is clean", orch.errors.length === 0, JSON.stringify(orch.errors).slice(0, 300));

  // ---- Settings: the model a session gets when it names none, per runner.
  await page.goto(`${base}/settings`);
  const defaultModel = page.getByLabel("Default model for mock");
  await defaultModel.waitFor({ timeout: 15000 });
  await defaultModel.selectOption("mock-2");
  await page.getByRole("button", { name: /^save/i }).first().click();
  await orch.bodyHas("Saved", 10000);
  await orch.shot("settings-defaults");
  const plain = await api("POST", "/sessions", { prompt: "No model named", permission_mode: "autonomous", repos: [] });
  check(
    "a session that names no model gets the settings' default for its runner",
    plain.body.session.model === "mock-2",
    JSON.stringify(plain.body.session),
  );
  // ---- Attachments: files go with the prompt and with a message, show in the transcript, are served inert and can be deleted.
  const att = await open(DESKTOP, "attachments");
  current = att;
  page = att.page;
  // A 1x1 PNG, so the thumbnail really decodes.
  const dot = Buffer.from(
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==",
    "base64",
  );
  await page.goto(`${base}/`);
  await page.waitForSelector(PROMPT);
  await page.fill(PROMPT, "Read the attached notes");
  await page.getByRole("button", { name: /permissions/i }).first().click();
  await page.getByRole("radio", { name: /autonomous/i }).check();
  await page.keyboard.press("Escape");
  await page.locator('input[type="file"]').setInputFiles([
    { name: "notes.md", mimeType: "text/markdown", buffer: Buffer.from("# notes\n") },
    { name: "dot.png", mimeType: "image/png", buffer: dot },
  ]);
  await att.bodyHas("dot.png");
  await page.waitForFunction(() => !document.body.innerText.includes("Uploading…"));
  check("picked files show as chips before sending", (await page.locator('[data-part="picked-files"] li').count()) === 2);
  await att.shot("composer");
  await page.getByRole("button", { name: /^start$/i }).click();
  await page.waitForURL(/\/s\//, { timeout: 10000 });
  const attSession = page.url().split("/s/")[1].split("/")[0];
  await page.waitForSelector('[data-part="sent-files"] img');
  const decoded = await page
    .locator('[data-part="sent-files"] img')
    .first()
    .evaluate((img) => img.complete && img.naturalWidth === 1);
  check("an attached image shows as a thumbnail", decoded);
  check("an attached text file shows as a named chip", (await page.locator('[data-part="sent-files"] a[download="notes.md"]').count()) === 1);
  const served = await page.evaluate(async (href) => {
    const answer = await fetch(href);
    return {
      type: answer.headers.get("content-type"),
      disposition: answer.headers.get("content-disposition"),
      policy: answer.headers.get("content-security-policy"),
      sniff: answer.headers.get("x-content-type-options"),
    };
  }, await page.locator('[data-part="sent-files"] a[download="notes.md"]').getAttribute("href"));
  check(
    "an attachment is served as a sandboxed download of plain text",
    served.type === "text/plain; charset=utf-8" &&
      served.disposition.startsWith("attachment;") &&
      served.policy === "default-src 'none'; sandbox" &&
      served.sniff === "nosniff",
    JSON.stringify(served),
  );
  await att.bodyHas("Review", 20000);
  // A message with a file and no text.
  await page.locator('form input[type="file"]').setInputFiles([
    { name: "build.log", mimeType: "text/plain", buffer: Buffer.from("error: boom\n") },
  ]);
  await page.waitForFunction(() => document.querySelector('[data-part="picked-files"]')?.textContent?.includes("12 B"));
  await page.getByRole("button", { name: /^send$/i }).click();
  await page.waitForSelector('[data-part="sent-files"] a[download="build.log"]');
  check("a message can be a file alone", true);
  await page.getByRole("button", { name: "Delete build.log" }).click();
  // A second press confirms: one tap never deletes a file.
  await page.getByRole("button", { name: "Confirm: delete build.log from the server" }).click();
  await page.waitForFunction(() =>
    [...document.querySelectorAll('[data-part="sent-files"] li')].some((li) => /build\.log/.test(li.textContent) && /deleted/.test(li.textContent)),
  );
  const gone = await page.evaluate(
    async (path) => (await fetch(path)).status,
    `/api/v1/sessions/${attSession}/attachments/x`,
  );
  check("a deleted attachment is marked and an unknown one is a 404", gone === 404);
  await att.shot("transcript");
  // Uploads not sent yet have a room of their own: past it, an upload is refused until some go.
  const waiting = [];
  let refusedUpload;
  for (let n = 0; n < 60 && !refusedUpload; n += 1) {
    const response = await fetch(`${base}/api/v1/attachments?name=w${n}.txt`, { method: "POST", body: `w${n}\n` });
    if (response.status === 201) waiting.push((await response.json()).id);
    else refusedUpload = { status: response.status, body: await response.text() };
  }
  check(
    "uploads waiting to be sent are capped",
    refusedUpload?.status === 409 && /send them or remove some/.test(refusedUpload.body),
    JSON.stringify({ waiting: waiting.length, refusedUpload }),
  );
  for (const id of waiting) await api("DELETE", `/attachments/${id}`);
  check("the attachments console is clean", att.errors.filter((e) => !/404/.test(e)).length === 0, JSON.stringify(att.errors).slice(0, 300));

  // ---- Worktrees: listed across sessions with what they hold, deleted with a confirmation, recreated.
  const wt = await open(DESKTOP, "worktrees");
  current = wt;
  page = wt.page;
  let listedTrees = (await api("GET", "/worktrees")).body;
  check("the worktrees of every session are listed", listedTrees.length >= 2, JSON.stringify(listedTrees.map((w) => w.repo_name)));
  // Each lives in its repo's own `.worktrees/`, which the repo's git never sees (workspace spec, section 2).
  const catalogNow = (await api("GET", "/repos")).body;
  const inRepo = listedTrees.every((w) => {
    const clone = catalogNow.find((r) => r.id === w.repo_id)?.path;
    const prefix = `${clone}/.worktrees/`;
    return clone !== undefined && w.path.startsWith(prefix) && !w.path.slice(prefix.length).includes("/");
  });
  check("a session's worktree lives in its repo's .worktrees folder", inRepo, JSON.stringify(listedTrees.map((w) => w.path)));
  const someClone = catalogNow.find((r) => r.id === listedTrees[0].repo_id).path;
  check("the repo's own git never lists .worktrees", !runGit(someClone, "status", "--porcelain", "--untracked-files=all").includes(".worktrees"));
  // Sizes are measured in the background: the list never waits, and they come in.
  for (let n = 0; n < 50 && listedTrees.some((w) => w.size_bytes === null); n += 1) {
    await new Promise((resolve) => setTimeout(resolve, 100));
    listedTrees = (await api("GET", "/worktrees")).body;
  }
  check("worktree sizes are measured off the request", listedTrees.every((w) => w.size_bytes > 0), JSON.stringify(listedTrees.map((w) => w.size_bytes)));
  // Without a pull request, a worktree is safe to delete once its branch is on the remote as a
  // branch of its own, nothing is unsaved and no agent runs there (workspace spec, section 2).
  const live = ["queued", "preparing", "running", "waiting"];
  const plainTree = listedTrees.find(
    (w) => w.pull_requests.length === 0 && w.uncommitted === 0 && !live.includes(w.session_status),
  );
  check("a worktree without a pull request is listed", plainTree !== undefined);
  check("without its branch on the remote it is not safe", plainTree && !plainTree.upstream);
  const bare = resolve(env.scratch, "remotes", `${plainTree.repo_name}.git`);
  runGit(env.scratch, "init", "-q", "--bare", bare);
  runGit(plainTree.path, "remote", "add", "origin", bare);
  runGit(plainTree.path, "push", "-q", "origin", plainTree.branch);
  const pushedTree = (await api("GET", "/worktrees")).body.find((w) => w.path === plainTree.path);
  check("once pushed, its branch has an upstream and nothing unpushed", pushedTree.upstream && pushedTree.unpushed === 0, JSON.stringify(pushedTree));
  // One with unsaved work, so the second confirmation is exercised too.
  const target = listedTrees.find((w) => w !== plainTree && (w.uncommitted > 0 || w.unpushed > 0)) ?? listedTrees[0];
  await page.goto(`${base}/worktrees`);
  await wt.bodyHas("Worktrees");
  await page.waitForSelector('[data-part="worktree"]');
  check("the page shows one row per worktree", (await page.locator('[data-part="worktree"]').count()) === listedTrees.length);
  const safeRow = page.locator('[data-part="worktree"]', { hasText: plainTree.session_title }).filter({ hasText: "Safe to delete" });
  check("the pushed worktree without a pull request is safe to delete", (await safeRow.count()) >= 1);
  await wt.shot("list");
  await page.getByRole("checkbox", { name: `Select ${target.repo_name} of ${target.session_title}` }).first().check();
  await page.getByRole("button", { name: /^delete 1 worktree$/i }).click();
  await page.waitForSelector('[data-part="confirm-removal"]');
  check("the test worktree holds unsaved work", target.uncommitted > 0 || target.unpushed > 0, JSON.stringify(target));
  const confirmButton = page.locator('[data-part="confirm-removal"]').getByRole("button", { name: /^delete 1 worktree$/i });
  check("unsaved work asks for a second yes", await confirmButton.isDisabled());
  await page.getByRole("checkbox", { name: /yes, lose/i }).check();
  await wt.shot("confirm");
  await confirmButton.click();
  await wt.bodyHas("Deleted 1 worktree");
  const afterTrees = (await api("GET", "/worktrees")).body;
  check("the deleted worktree is gone from the list", afterTrees.length === listedTrees.length - 1);
  await page.goto(`${base}/s/${target.session_id}`);
  await page.waitForSelector('[data-part="worktree-removed"]');
  check("the session says its worktree was deleted", true);
  const changesAfter = await api("GET", `/sessions/${target.session_id}/changes`);
  check("the session's changes still read", changesAfter.status === 200);
  await page.getByRole("button", { name: "Recreate worktree" }).first().click();
  await page.waitForFunction(() => !document.querySelector('[data-part="worktree-removed"]'), null, { timeout: 15000 });
  check("a deleted worktree can be recreated", (await api("GET", "/worktrees")).body.length === listedTrees.length);

  // Setup progress: delta-web's worktree is recreated while the page watches. Its setup runs a few
  // seconds (repo, time, last lines), fails (log, Retry), then passes on Retry (workspace spec, section 2).
  const deltaTree = listedTrees.find((w) => w.repo_name === "delta-web" && w !== target);
  check("a delta-web worktree is there to recreate", deltaTree !== undefined);
  const deltaClone = (await api("GET", "/repos")).body.find((r) => r.name === "delta-web").path;
  writeFileSync(`${env.scratch}/setup-sleep`, "4");
  writeFileSync(`${env.scratch}/break-setup`, "");
  runGit(deltaClone, "worktree", "remove", "--force", deltaTree.path);
  await page.goto(`${base}/s/${deltaTree.session_id}`);
  await page.waitForSelector(TRANSCRIPT);
  const recreating = api("POST", `/sessions/${deltaTree.session_id}/repos/${deltaTree.session_repo_id}/worktree`);
  const progress = page.locator('[data-part="setup-progress"][data-state="running"]');
  await progress.waitFor({ timeout: 15000 });
  await page.waitForFunction(
    () => document.querySelector('[data-part="setup-tail"]')?.textContent?.includes("preparing delta-web"),
    null,
    { timeout: 10000 },
  );
  check("a running setup names its repo and shows what it printed", (await progress.innerText()).includes("delta-web"));
  await page.waitForTimeout(1500);
  const elapsed = await page.locator('[data-part="setup-elapsed"]').innerText();
  check("a running setup counts its time", /\d s$/.test(elapsed) && elapsed !== "0 s", elapsed);
  await wt.shot("setup-running");
  const failedSetup = page.locator('[data-part="setup-progress"][data-state="failed"]');
  await failedSetup.waitFor({ timeout: 20000 });
  check("a recreate answers once its setup ended", (await recreating).status === 201);
  await failedSetup.getByText("Log").click();
  check("a failed setup keeps its log", (await failedSetup.innerText()).includes("setup is broken on purpose"));
  await wt.shot("setup-failed");
  rmSync(`${env.scratch}/break-setup`);
  writeFileSync(`${env.scratch}/setup-sleep`, "0");
  await failedSetup.getByRole("button", { name: "Retry" }).click();
  await page.waitForFunction(() => !document.querySelector('[data-part="setup-progress"]'), null, { timeout: 20000 });
  check("Retry runs the setup again and a pass clears the notice", true);
  check("the worktrees console is clean", wt.errors.length === 0, JSON.stringify(wt.errors).slice(0, 300));

  // ---- Shortcuts: the command palette, a panel key, and a key rebound in Settings.
  const keys = await open(DESKTOP, "shortcuts");
  current = keys;
  page = keys.page;
  await page.goto(`${base}/s/${target.session_id}`);
  await page.waitForSelector(TRANSCRIPT);
  await page.locator("body").click({ position: { x: 5, y: 5 } }).catch(() => {});
  await page.keyboard.press("Alt+2");
  await page.waitForURL(/\/changes/, { timeout: 5000 }).catch(() => {});
  check("Alt+2 shows the Changes panel", /\/changes/.test(page.url()), page.url());
  await page.keyboard.press("Control+K");
  await page.waitForSelector('[data-part="palette"]');
  await keys.shot("palette");
  await page.keyboard.type("usage");
  await page.keyboard.press("Enter");
  await page.waitForURL(/\/usage$/, { timeout: 5000 }).catch(() => {});
  check("the palette opens a page by its name", /\/usage$/.test(page.url()), page.url());
  await page.goto(`${base}/settings`);
  await page.getByRole("button", { name: "Change the key of New session" }).click();
  await page.keyboard.press("Alt+J");
  await keys.bodyHas("Alt+J");
  await keys.shot("settings");
  await page.locator("h1").click();
  await page.keyboard.press("Alt+J");
  await page.waitForURL(`${base}/`, { timeout: 5000 }).catch(() => {});
  check("a rebound key runs its command", new URL(page.url()).pathname === "/", page.url());
  // Open Work (Alt+W) goes to the Work page the github stream added.
  await page.locator("h1").first().click().catch(() => {});
  await page.keyboard.press("Alt+W");
  await page.waitForURL(`${base}/work`, { timeout: 5000 }).catch(() => {});
  check("Open Work opens the Work page", new URL(page.url()).pathname === "/work", page.url());
  check("the shortcuts console is clean", keys.errors.length === 0, JSON.stringify(keys.errors).slice(0, 300));

  // ---- The workflow editor: a new workflow from the form, checked by the engine, YAML in sync, saved and committed.
  const wf = await open(DESKTOP, "workflow-editor");
  current = wf;
  page = wf.page;
  await page.goto(`${base}/workflows/new`);
  await page.waitForSelector('[data-part="workflow-problems"]');
  await page.getByLabel("File name (the id)").fill("e2e-flow");
  await page.getByRole("group", { name: "Add a node" }).getByRole("button", { name: "Check" }).click();
  await page.waitForSelector('[data-part="node-form"]');
  // Wire the agent's done port to the new check, and the check's pass to the end.
  await page.getByRole("group", { name: "Nodes" }).getByRole("button", { name: "work" }).click();
  await page.locator('[data-part="node-form"] label', { hasText: /^done/ }).locator("select").selectOption("check");
  await page.getByRole("group", { name: "Nodes" }).getByRole("button", { name: "check", exact: true }).click();
  await page.locator('[data-part="node-form"] label', { hasText: /^pass/ }).locator("select").selectOption("done");
  await wf.bodyHas("The engine accepts this workflow.", 10000);
  // The + beyond a free way out adds a node there, wired; Mod+Z takes it back, Mod+Shift+Z redoes it.
  await page.locator('g.wplus[aria-label="Add a node after check fail"]').click();
  await page.getByRole("group", { name: "Add a node" }).getByRole("button", { name: "End" }).click();
  await page.waitForSelector('g.wnode[data-node="end"]');
  check("the + wires the new node to its way out", (await page.locator('[data-part="node-form"] h2').innerText()).includes("End"));
  await page.locator("h1").click();
  await page.keyboard.press("Control+z");
  await page.waitForSelector('g.wnode[data-node="end"]', { state: "detached", timeout: 5000 }).catch(() => {});
  check("Mod+Z undoes the graph's last edit", (await page.locator('g.wnode[data-node="end"]').count()) === 0);
  await page.keyboard.press("Control+Shift+z");
  await page.waitForSelector('g.wnode[data-node="end"]', { timeout: 5000 }).catch(() => {});
  check("Mod+Shift+Z redoes it", (await page.locator('g.wnode[data-node="end"]').count()) === 1);
  await page.keyboard.press("Control+z");
  // Fit shows the whole drawing inside its frame.
  await page.getByRole("button", { name: "Fit" }).click();
  const inside = await page.evaluate(() => {
    const frame = document.querySelector('svg[aria-label="Workflow graph"]').getBoundingClientRect();
    return [...document.querySelectorAll("g.wnode")].every((node) => {
      const box = node.getBoundingClientRect();
      return box.left >= frame.left && box.right <= frame.right && box.top >= frame.top && box.bottom <= frame.bottom;
    });
  });
  check("Fit shows every node inside the frame", inside);
  await wf.bodyHas("The engine accepts this workflow.", 10000);
  await wf.shot("graph");
  await page.getByRole("tab", { name: "YAML" }).click();
  await page
    .waitForFunction(() => document.querySelector('[data-part="workflow-yaml"]')?.value.includes("from: check.pass"), null, { timeout: 10000 })
    .catch(() => {});
  const yamlText = await page.locator('[data-part="workflow-yaml"]').inputValue();
  check("the YAML follows the graph", yamlText.includes("from: work.done") && yamlText.includes("to: check"), yamlText.slice(0, 200));
  await page.locator('[data-part="workflow-yaml"]').fill(yamlText.replace("version: 1", "version: 2"));
  await wf.bodyHas("The engine refuses it", 10000);
  check("the engine's errors show while typing the YAML", true);
  await page.locator('[data-part="workflow-yaml"]').fill(yamlText);
  await wf.bodyHas("The engine accepts this workflow.", 10000);
  await wf.shot("yaml");
  await page.getByRole("button", { name: "Review and save" }).click();
  await page.waitForSelector('[data-part="workflow-review"]');
  await page.getByRole("button", { name: "Save and commit" }).click();
  await wf.bodyHas("and committed", 15000);
  const listedFlows = (await api("GET", "/workflows")).body;
  check("the saved workflow is listed and valid", listedFlows.some((w) => w.id === "e2e-flow" && w.graph), JSON.stringify(listedFlows.map((w) => w.id)));
  const source = await api("GET", "/workflows/e2e-flow/source");
  check("the file is in the home repo", source.status === 200 && source.body.path === ".calin/workflows/e2e-flow.yaml");
  check("the workflow editor console is clean", wf.errors.length === 0, JSON.stringify(wf.errors).slice(0, 300));

  // ---- The plan runs out: with no fallback the session waits, and resumes on a click.
  const lim = await open(DESKTOP, "limits");
  current = lim;
  page = lim.page;
  const statusOf = async (id) => (await api("GET", `/sessions/${id}`)).body.session.status;
  const settled = async (id, wanted) => {
    for (let i = 0; i < 80 && (await statusOf(id)) !== wanted; i++) await new Promise((r) => setTimeout(r, 250));
    return statusOf(id);
  };
  const limited = await api("POST", "/sessions", { prompt: "Rename the flag demo: limit", permission_mode: "autonomous", repos: [] });
  const limitedId = limited.body.session.id;
  await page.goto(`${base}/s/${limitedId}`);
  const hold = page.getByRole("region", { name: "Plan limit reached" });
  await hold.waitFor({ timeout: 20000 });
  check("a lead out of its plan parks the session and says when it resets", /5-hour window is spent; it resets at/.test(await hold.innerText()), await hold.innerText());
  check("the transcript says why it waits", /reached its 5-hour limit\. No fallback is free/.test(await page.locator(TRANSCRIPT).innerText()));
  await lim.shot("limit-wait");
  await hold.getByRole("button", { name: "Resume" }).click();
  check("resume runs the turn again and the session comes to rest", (await settled(limitedId, "review")) === "review");

  // ---- Fallback in Settings: pairs added, reordered by keyboard, removed, saved.
  await page.goto(`${base}/settings`);
  const fallbackGroup = page.getByRole("group", { name: "Fallback at the plan limit" });
  await fallbackGroup.waitFor({ timeout: 15000 });
  await fallbackGroup.getByRole("switch").check();
  const addPair = async (model) => {
    await fallbackGroup.getByLabel("Model", { exact: true }).selectOption(model);
    await fallbackGroup.getByRole("button", { name: "Add", exact: true }).click();
  };
  await addPair("mock-2");
  await addPair("");
  await addPair("mock-1");
  await fallbackGroup.getByRole("button", { name: "Remove mock · mock-1" }).focus();
  await page.keyboard.press("Alt+ArrowUp");
  await page.keyboard.press("Alt+ArrowUp");
  await fallbackGroup.getByRole("button", { name: "Remove mock · default" }).click();
  await lim.shot("settings-fallback");
  await page.getByRole("button", { name: /^save/i }).first().click();
  await lim.bodyHas("Saved", 10000);
  const savedFallback = (await api("GET", "/settings")).body.fallback;
  check(
    "the fallback order is saved as arranged",
    savedFallback.enabled && JSON.stringify(savedFallback.order.map((p) => p.model)) === JSON.stringify(["mock-1", "mock-2"]),
    JSON.stringify(savedFallback),
  );

  // ---- With another runner in the order, a lead that runs out hands its turn over.
  const withCodex = (await api("GET", "/settings")).body;
  withCodex.fallback.order.push({ runner: "codex", model: "gpt-6" });
  await api("PUT", "/settings", withCodex);
  const handed = await api("POST", "/sessions", { prompt: "Rename the flag again demo: limit", permission_mode: "autonomous", repos: [] });
  const handedId = handed.body.session.id;
  check("a session that ran out goes on elsewhere and comes to rest", (await settled(handedId, "review")) === "review");
  await page.goto(`${base}/s/${handedId}`);
  await lim.bodyHas("continued on codex", 15000);
  check("the transcript says the plan ran out and where it went on", /mock reached its 5-hour limit; continued on codex · gpt-6\./.test(await page.locator(TRANSCRIPT).innerText()));
  await lim.shot("limit-fallback");
  check("the limits console is clean", lim.errors.length === 0, JSON.stringify(lim.errors).slice(0, 300));

  // ---- Cost and plan use in every session, no budget anywhere; the list ordered by cost.
  const use = await open(DESKTOP, "cost");
  current = use;
  page = use.page;
  await page.goto(`${base}/`);
  await page.waitForSelector(PROMPT);
  const pillNames = await page.locator('[aria-label="Session options"] button[aria-haspopup="dialog"]').allInnerTexts();
  check("the composer has no Budget pill", !pillNames.some((name) => /budget/i.test(name)), JSON.stringify(pillNames));
  await use.shot("composer-no-budget");
  const costly = await api("POST", "/sessions", { prompt: "Write the notes", permission_mode: "autonomous", repos: [] });
  const costlyId = costly.body.session.id;
  check("a session has no budget field", !("budget" in costly.body.session), Object.keys(costly.body.session).join(","));
  check("the first turn comes to rest", (await settled(costlyId, "review")) === "review");
  await page.goto(`${base}/s/${costlyId}`);
  const meter = page.getByRole("button", { name: "Cost and plan use" });
  await meter.waitFor({ timeout: 15000 });
  await page.waitForSelector('[data-part="cost"]', { timeout: 15000 });
  const line = (await meter.innerText()).replace(/\s+/g, " ");
  check("the header shows the estimated cost and the 5-hour use", /≈ \$[0-9.]+.*5h \d+%/.test(line), line);
  // The mock reports no weekly window: it is left out rather than shown as 0%.
  check("a window no runner reported is left out", !/7d/.test(line), line);
  check("the cost says it is an estimate", /Estimated cost/.test((await page.locator('[data-part="cost"]').getAttribute("title")) ?? ""));
  check("the budget route is gone", [404, 405].includes((await api("PUT", `/sessions/${costlyId}/budget`, { tokens: 5 })).status));
  await use.shot("session-cost");
  await meter.click();
  await page.getByRole("dialog", { name: "Cost and plan use" }).waitFor({ timeout: 5000 });
  await use.shot("cost-popover");
  await page.keyboard.press("Escape");

  // ---- The list ordered by cost, remembered across a reload.
  await page.getByLabel("Order").selectOption("cost");
  await page.waitForFunction(() => document.querySelector('[data-part="share"]') !== null, null, { timeout: 5000 });
  await page.reload();
  await page.getByLabel("Order").waitFor({ timeout: 10000 });
  check("the list's order is remembered", (await page.getByLabel("Order").inputValue()) === "cost");
  check("ordered by cost, a row shows its estimated cost", /≈ \$|tok/.test(await page.locator('[data-part="share"]').first().innerText()));
  await use.shot("sessions-by-cost");
  check("the cost console is clean", use.errors.filter((e) => !/40[59]/.test(e)).length === 0, JSON.stringify(use.errors).slice(0, 300));

  // ---- Archiving: out of the list, whole by its address, back with Unarchive (workspace spec, section 5).
  await page.goto(`${base}/s/${costlyId}`);
  const rowLink = `nav[aria-label="Sessions"] a[href="/s/${costlyId}"]`;
  await page.waitForSelector(rowLink, { timeout: 10000 });
  await page.getByRole("button", { name: "Archive", exact: true }).click();
  await page.waitForSelector('[data-part="archived-note"]', { timeout: 10000 });
  await page.waitForFunction((sel) => document.querySelector(sel) === null, rowLink, { timeout: 10000 });
  check("an archived session leaves the list and takes no message", (await page.locator(MESSAGE).count()) === 0);
  check("a script cannot unarchive it", (await api("POST", `/sessions/${costlyId}/unarchive`, undefined, { stranger: true })).status === 403);
  const listTabs = page.getByRole("tablist", { name: "Session lists" });
  check("the Archived tab counts it", /Archived\s*1/.test(await listTabs.getByRole("tab", { name: /^Archived/ }).innerText()));
  await listTabs.getByRole("tab", { name: /^Archived/ }).click();
  await page.waitForSelector(`a[href="/s/${costlyId}"] [data-part="archived"]`, { timeout: 10000 });
  check("the Archived tab lists it, marked", true);
  await use.shot("sessions-archived");
  // Unarchive from its row, by keyboard: the row's button is a tab stop of its own.
  const rowUnarchive = page.locator(`nav[aria-label="Sessions"] button[aria-label^="Unarchive"]`).first();
  await rowUnarchive.focus();
  await page.keyboard.press("Enter");
  await page.waitForSelector(MESSAGE, { timeout: 10000 });
  check("Unarchive from the row gives the message box back", !(await api("GET", `/sessions/${costlyId}`)).body.session.archived);
  await listTabs.getByRole("tab", { name: /^Sessions/ }).click();
  await page.waitForSelector(rowLink, { timeout: 10000 });
  check("the session is back under Sessions", true);
  // The session page's own Unarchive still works.
  await page.getByRole("button", { name: "Archive", exact: true }).click();
  await page.waitForSelector('[data-part="archived-note"]', { timeout: 10000 });
  await page.getByRole("button", { name: "Unarchive", exact: true }).click();
  await page.waitForSelector(MESSAGE, { timeout: 10000 });
  check("Unarchive on the session page still works", !(await api("GET", `/sessions/${costlyId}`)).body.session.archived);

  // ---- First run from the web app: set up a home repo, then add the repos of a folder (workspace spec, section 6).
  const settingsNow = (await api("GET", "/settings")).body;
  await api("PUT", "/settings", { ...settingsNow, home_repo: null });
  const firstRun = await open(DESKTOP, "first-run");
  current = firstRun;
  page = firstRun.page;
  await page.goto(`${base}/`);
  await page.waitForSelector('[data-part="home-first-run"]', { timeout: 10000 });
  check("the home page says there is no home repo", true);
  await page.getByRole("link", { name: "Set up a home repo" }).click();
  await page.waitForURL(/\/settings#home-repo$/);
  const freshHome = `${env.scratch}/fresh-home`;
  await page.getByLabel("Folder", { exact: true }).fill(freshHome);
  await page.getByRole("button", { name: "Show what will be written" }).click();
  const plan = page.locator('[data-part="home-plan"]');
  await plan.waitFor({ timeout: 10000 });
  const planText = await plan.innerText();
  check(
    "the set-up says what it will write before writing it",
    planText.includes(".calin/repos.yaml") && planText.includes("git init") && !existsSync(freshHome),
  );
  await page.getByRole("button", { name: "Set up the home repo here" }).click();
  await page.locator('[data-part="add-repos"]').waitFor({ timeout: 10000 });
  check("the folder is now the home repo", (await api("GET", "/settings")).body.home_repo?.endsWith("fresh-home"));
  // A folder with two clones, found through the folder picker.
  await repo("gamma-lib", { "README.md": "# gamma\n" }, { under: "more" });
  await repo("delta-cli", { "README.md": "# delta\n" }, { under: "more" });
  await page.locator('[data-part="add-repos"]').getByRole("button", { name: "Browse…" }).click();
  const picker = page.getByRole("region", { name: "Choose the folder to scan" });
  await picker.getByLabel("Go to folder").fill(`${env.scratch}/more`);
  await picker.getByLabel("Go to folder").press("Enter");
  await picker.getByRole("button", { name: /^gamma-lib/ }).waitFor({ timeout: 10000 });
  check("the picker marks the clones", (await picker.innerText()).includes("git repo"));
  await picker.getByRole("button", { name: "Scan this folder" }).click();
  const found = page.getByRole("list", { name: "Repos found" });
  await found.waitFor({ timeout: 10000 });
  const ticked = await found.getByRole("checkbox").evaluateAll((boxes) => boxes.map((box) => box.checked));
  check("both clones are found and ticked", JSON.stringify(ticked) === "[true,true]", JSON.stringify(ticked));
  await page.getByRole("button", { name: "Add 2 repos to the home repo" }).click();
  await page.getByRole("status").filter({ hasText: "Added" }).waitFor({ timeout: 10000 });
  check("Settings says repos.yaml is not committed", await page.locator('[data-part="home-uncommitted"]').isVisible());
  const reposFile = readFileSync(`${freshHome}/.calin/repos.yaml`, "utf8");
  check("they are added to repos.yaml, not committed", /gamma-lib:/.test(reposFile) && /delta-cli:/.test(reposFile));
  await page.locator('[data-part="home-uncommitted"]').getByRole("button", { name: "Commit" }).click();
  await page.locator('[data-part="home-uncommitted"]').waitFor({ state: "detached", timeout: 10000 });
  check("Commit commits repos.yaml alone", runGit(freshHome, "log", "-1", "--format=%s").trim() === "chore(home): add repos");
  await page.goto(`${base}/`);
  await page.waitForSelector(PROMPT);
  await page.getByRole("button", { name: /^Repos/ }).click();
  const inPicker = await Promise.all(
    ["gamma-lib", "delta-cli"].map((name) =>
      page.getByRole("checkbox", { name: new RegExp(name) }).waitFor({ timeout: 10000 }).then(() => true, () => false),
    ),
  );
  check("the added repos are offered in the Repos pill", inPicker.every(Boolean), JSON.stringify(inPicker));
  await page.keyboard.press("Escape");
  check("the first-run console is clean", firstRun.errors.length === 0, JSON.stringify(firstRun.errors).slice(0, 300));

  failed = env.results.some((result) => !result.ok);
} catch (error) {
  console.log(`FAIL  the run broke: ${error.message.split("\n")[0]}`);
  await current?.shot("failure").catch(() => {});
  failed = true;
} finally {
  await env.close();
}

console.log(failed ? "\nE2E FAILED" : `\nE2E PASSED (${env.results.length} checks)`);
process.exit(failed ? 1 : 0);
