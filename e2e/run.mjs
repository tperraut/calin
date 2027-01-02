// Usage: node run.mjs <path to calin binary> [screenshot dir]
// Exit codes: 0 every check passed, 1 a check failed or the run broke, 2 no browser available.
//
// Drives the web app the binary serves (apps/app) in local mode with the mock runner. Elements are
// found by role, label and address rather than by their exact words where the app allows it.

import { execFileSync } from "node:child_process";
import { existsSync, mkdirSync, readFileSync, renameSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { DESKTOP, NoBrowser, PHONE, runGit, screenshotDir, start } from "./harness.mjs";
import { idleHandoff } from "./idle-handoff.mjs";

const binary = resolve(process.argv[2] ?? "../target/go/calin");
const shots = screenshotDir(process.argv[3]);

let env;
try {
  env = await start({
    binary,
    shots,
    // A Claude Code folder of its own, so that Settings lists known agents and skills and never
    // this machine's.
    serverEnv: (_port, { scratch }) => {
      const claude = join(scratch, "claude");
      mkdirSync(join(claude, "agents"), { recursive: true });
      mkdirSync(join(claude, "skills", "e2e-skill"), { recursive: true });
      writeFileSync(join(claude, "agents", "e2e-reviewer.md"), "---\nname: e2e-reviewer\ndescription: Reviews the e2e diff.\n---\n\n# E2E reviewer\n\nReads the **whole** file.\n");
      writeFileSync(join(claude, "skills", "e2e-skill", "SKILL.md"), "---\nname: e2e-skill\ndescription: Does the e2e thing.\n---\nBody\n");
      return { CLAUDE_CONFIG_DIR: claude, CALIN_CHECK_OUTPUT: "1" };
    },
  });
} catch (error) {
  if (error instanceof NoBrowser) {
    console.log(`\nE2E SKIPPED: ${error.message}\nThis is not a pass.\n`);
    process.exit(2);
  }
  throw error;
}

/**
 * What a table's column lines look like: for each column boundary the distance between the
 * header separator's visible line and the first body row's line, their heights, and the side
 * padding of every header and body cell.
 */
const tableLines = (page, label) =>
  page.evaluate((name) => {
    const table = document.querySelector(`[role=table][aria-label="${name}"]`);
    const head = [...table.querySelectorAll("[role=separator] > span > span")].map((one) => one.getBoundingClientRect());
    const body = [...table.querySelector("[role=rowgroup] [role=row]").querySelectorAll("[data-line]")].map((one) => one.getBoundingClientRect().x);
    const cells = [...table.querySelectorAll("[role=presentation][class*=px-3], [role=cell]")];
    const pads = new Set(cells.flatMap((one) => [getComputedStyle(one).paddingLeft, getComputedStyle(one).paddingRight]));
    return {
      counts: [head.length, body.length],
      gaps: head.map((rect, at) => Math.abs(rect.x - body[at])),
      heights: [...new Set(head.map((rect) => Math.round(rect.height)))],
      headerHeight: Math.round(table.querySelector("[role=row]").getBoundingClientRect().height),
      pads: [...pads],
    };
  }, label);

/** The task id in an address of the app: `/tasks/{id}` and anything after it. */
const taskOf = (url) => new URL(url).pathname.split("/")[2];
/** A link of the team's graph that opens an agent's conversation. */
const agentLink = (page) => page.getByRole("link", { name: /Open its conversation$/ }).first();
const openFlow = (view) => view.getByRole("tablist", { name: "Task tools" }).getByRole("tab", { name: "Flow" }).click();
/**
 * Opens the lead's conversation from the graph. A task just started from the New task page gets
 * there by itself, so the link may be gone before it is clicked. Each try is short: a click still
 * waiting for its link would fire on the next graph the page shows.
 */
const leadChat = async (page) => {
  for (let tries = 0; tries < 30 && !/[?&]agent=/.test(page.url()); tries++)
    await agentLink(page).click({ timeout: 1000 }).catch(() => {});
  await page.waitForURL(/[?&]agent=/, { timeout: 5000 });
};
/** A state icon, by the state's name (src/ui/states.ts). */
const stateIcon = (scope, name) => scope.getByRole("img", { name, exact: true }).first();
/** Wider than the window: a phone page must never scroll sideways. */
const overflows = (page) => page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);
const taskPrompt = (page) => page.getByRole("combobox", { name: "What should be done" });
const skillOption = (page) => page.getByRole("option", { name: /\$e2e-skill/ });

let failed = false;
let current;
try {
  const { base, api, check, open, repo, container } = env;
  const checkTaskPicker = async (view, viewport) => {
    const option = skillOption(view.page);
    await option.waitFor();
    const target = await option.boundingBox();
    const box = await view.page.locator('[data-part="composer"]').boundingBox();
    check(`New task suggestions clear the controls at ${viewport.width}px`,
      target.y >= box.y + box.height && target.y + target.height <= viewport.height &&
      (viewport !== PHONE || target.height >= 44) && !(await overflows(view.page)));
    await view.shot("new-task-skills");
  };
  const checkCodeSample = async (page, width) => {
    const preview = page.locator('[data-part="markdown-preview"]');
    const gaps = await preview.locator("pre").evaluate((pre) => {
      const text = document.createRange();
      text.selectNodeContents(pre.querySelector("code"));
      const left = pre.getBoundingClientRect().left + pre.clientLeft;
      const start = text.getBoundingClientRect().left - left;
      pre.scrollLeft = pre.scrollWidth;
      const end = left + pre.clientWidth - text.getBoundingClientRect().right;
      return { start, end, scrolled: pre.scrollLeft };
    });
    check(`long code has equal padding at both ends at ${width}px`,
      gaps.scrolled > 0 && gaps.start > 0 && Math.abs(gaps.start - gaps.end) < 1, JSON.stringify(gaps));
    const copy = preview.getByRole("button", { name: "Copy code" });
    const box = await copy.boundingBox({ timeout: 1500 }).catch(() => null);
    check(`the code copy button stays visible at ${width}px`,
      box && box.x >= 0 && box.x + box.width <= width && (width !== PHONE.width || (box.width >= 44 && box.height >= 44)));
  };

  /** Waits until the session's status is one of `statuses` (the server's own words); returns it. */
  async function settled(id, ...statuses) {
    let status;
    for (let i = 0; i < 160; i++) {
      status = (await api("GET", `/sessions/${id}`)).body.session.status;
      if (statuses.includes(status)) return status;
      await new Promise((r) => setTimeout(r, 250));
    }
    return status;
  }
  /** Starts a session through the API, as setup for what the page is checked on. */
  async function startTask(prompt, repos = [], mode = "autonomous", workflow) {
    const made = await api("POST", "/sessions", {
      prompt,
      permission_mode: mode,
      workflow,
      repos: repos.map((r) => ({ repo_id: r.id })),
    });
    if (made.status !== 201) throw new Error(`could not start "${prompt}": ${JSON.stringify(made.body)}`);
    return made.body.session.id;
  }

  const readmeText = ["# alpha service", "", "```sh", "echo " + "sample ".repeat(40) + "end", "```", ""].join("\n");
  const alpha = await repo("alpha-svc", { "README.md": readmeText, "src/main.rs": "fn main() {}\n" });
  const beta = await repo("beta-web", { "README.md": "# beta web\n" });

  // ---- Start a task in dry run, follow it live, answer its permission requests (desk).
  const desk = await open(DESKTOP, "desk");
  current = desk;
  let page = desk.page;
  // Home on a desk is the new-task page itself; the name at the head of the left panel leads there.
  await page.goto(`${base}/github/issues`);
  await page.locator("nav > header a").first().click();
  await taskPrompt(page).waitFor({ timeout: 15000 });
  check("the app's name leads home, which is the new-task page on a desk", new URL(page.url()).pathname === "/" && (await page.getByRole("heading", { name: "New task" }).count()) === 1);
  await page.goto(`${base}/new`);
  const what = taskPrompt(page);
  await what.waitFor();
  await what.fill("Check with $e2");
  await checkTaskPicker(desk, DESKTOP);
  await what.press("Escape");
  check("Escape hides New task suggestions and keeps the draft", await skillOption(page).isHidden() && (await what.inputValue()) === "Check with $e2");
  await what.pressSequentially(" or /e2");
  await page.getByRole("option", { name: /\/e2e-skill/ }).waitFor();
  await what.press("Tab");
  check("a new slash completes inline in New task", (await what.inputValue()) === "Check with $e2 or /e2e-skill ");
  check(
    "no bar across the top: the left panel starts with the app's name and version, then Search and New task, and the page starts at the top of the window",
    /^Calin - (dev|v\d)/.test(await page.locator("nav > header a").first().innerText()) &&
      (await page.locator("main").evaluate((main) => Math.round(main.getBoundingClientRect().top))) === 0 &&
      (await page.locator("header input").count()) === 0 &&
      (await page.locator("header").getByRole("link", { name: "Search", exact: true }).isVisible()),
  );
  // No task has run yet: the server asked the runner for the plan's limits when it started.
  const startRing = page.locator("footer").getByRole("img", { name: /^5 hour limit: \d+% used$/ });
  await startRing.waitFor({ timeout: 15000 }).catch(() => {});
  check(
    "right after the start, with no task run, the status bar shows the 5 hour ring",
    /^\d+$/.test(((await startRing.textContent().catch(() => "")) ?? "").trim()),
  );
  await what.fill("Add a health check endpoint\nand cover it with a test.");
  // The text is a draft: it survives leaving the page, and the box is empty once the task starts.
  // The options the user changed and the attached files stay with it.
  const optionOf = (group, name) => page.getByRole("group", { name: group, exact: true }).getByRole("button", { name, exact: true });
  const draftFile = page.getByRole("list", { name: "Attached files" }).getByText("draft.txt");
  await optionOf("Effort", "low").click();
  await page.locator('input[type="file"]').setInputFiles({ name: "draft.txt", mimeType: "text/plain", buffer: Buffer.from("kept\n") });
  await page.getByRole("button", { name: "Remove draft.txt" }).waitFor();
  await page.getByRole("list", { name: "Attached files" }).getByText("Sending…").waitFor({ state: "hidden" });
  await page.goto(`${base}/settings`);
  await page.goto(`${base}/new`);
  await what.waitFor();
  check(
    "the text typed in the new task box is still there after leaving and coming back",
    (await what.inputValue()) === "Add a health check endpoint\nand cover it with a test.",
  );
  check(
    "the option changed and the file attached are still there too",
    (await optionOf("Effort", "low").getAttribute("aria-pressed")) === "true" && (await draftFile.isVisible()),
  );
  await optionOf("Effort", "Default").click();
  await page.getByRole("button", { name: "Remove draft.txt" }).click();
  const runners = (await api("GET", "/runners")).body;
  const mock = runners.find((r) => r.id === "mock");
  const modelGroup = (page) => page.getByRole("group", { name: "Model", exact: true });
  const offered = await modelGroup(page).getByRole("button").allInnerTexts();
  check(
    "the planner's models are the tool's own, after Default",
    offered.length === (mock?.models.length ?? -1) + 1,
    JSON.stringify(offered),
  );
  check(
    "the planner is the role selected for a new task",
    (await page
      .getByRole("group", { name: "Role" })
      .getByRole("button", { name: "planner", exact: true })
      .getAttribute("aria-pressed")) === "true",
  );
  const second = mock.models[1];
  const secondModel = (page) => modelGroup(page).getByRole("button", { name: second.label, exact: true });
  const switchModel = async (page) => {
    await page.getByRole("button", { name: /^model: / }).click();
    await secondModel(page).click();
    await page.getByRole("button", { name: `model: ${second.label}`, exact: true }).waitFor({ timeout: 15000 });
  };
  await secondModel(page).click();
  await page.getByRole("group", { name: "Permissions" }).getByRole("button", { name: "Ask", exact: true }).click();
  await desk.shot("new-task");
  await page.getByRole("button", { name: /^Start/ }).click();
  await page.waitForURL(/\/tasks\/[^/?]+/, { timeout: 15000 });
  await page.waitForURL(/[?&]agent=/, { timeout: 15000 }).catch(() => {});
  const askId = taskOf(page.url());
  const askLead = (await api("GET", `/sessions/${askId}`)).body.agents[0]?.id;
  check("a started task opens on the chat of the agent that was started", new URL(page.url()).pathname === `/tasks/${askId}` && new URL(page.url()).searchParams.get("agent") === askLead, page.url());
  // The socket brings the state: nothing reloads the page.
  const livePermission = await stateIcon(page, "Permission")
    .waitFor({ timeout: 20000 })
    .then(() => true, () => false);
  check("the task's state follows the server live: it waits for a permission", livePermission);
  const favicon = page.locator('link[rel="icon"]');
  const dot = await favicon.evaluate(async (link) => {
    const image = new Image();
    image.src = link.href;
    await image.decode();
    const context = document.createElement("canvas").getContext("2d");
    context.drawImage(image, 0, 0, 32, 32);
    return [...context.getImageData(26, 26, 1, 1).data];
  });
  check("the tab shows a yellow dot for a pending permission", dot[0] > 220 && dot[1] > 180 && dot[2] < 140 && dot[3] === 255, JSON.stringify(dot));
  const askDetail = (await api("GET", `/sessions/${askId}`)).body;
  check(
    "the planner runs on the tool and model chosen, in the mode chosen",
    askDetail.agents[0]?.model === second.id && askDetail.session.permission_mode === "ask",
    JSON.stringify([askDetail.agents[0]?.model, askDetail.session.permission_mode]),
  );
  // A process on this machine that is not the paired browser cannot answer, start or steer an
  // agent (GitHub work spec, section 7.1); the paired page below answers with no dialog.
  const byScript = [
    await api("POST", `/sessions/${askId}/permissions/any`, { decision: "allow" }, { stranger: true }),
    await api("POST", "/sessions", { prompt: "from a script", repos: [] }, { stranger: true }),
    await api("POST", `/sessions/${askId}/messages`, { text: "from a script" }, { stranger: true }),
  ].map((reply) => reply.status);
  check("a script that is not the paired browser makes no agent act", byScript.every((s) => s === 403), byScript.join(","));

  // Leaving the task and opening it again from a bare link returns to the agent's conversation.
  const inAgent = page.url();
  await page.goto(`${base}/archived`);
  await page.goto(`${base}/tasks/${askId}`);
  await page.waitForURL(/[?&]agent=/, { timeout: 10000 });
  check("coming back to a task restores the agent open in it", page.url() === inAgent, page.url());
  const allowOnce = page.getByRole("button", { name: "Allow once" });
  await allowOnce.first().waitFor({ timeout: 20000 });
  check("the permission request shows what the agent asks to run", await page.getByLabel("What the agent asks to run").first().isVisible());
  await desk.shot("permission");
  // The mock asks once for its command and once for its edit.
  for (let i = 0; i < 2; i++) {
    await allowOnce.first().waitFor({ timeout: 20000 });
    await allowOnce.first().click();
    await page.waitForTimeout(400);
  }
  check("answered, the task comes to rest for review", (await settled(askId, "review")) === "review");
  await stateIcon(page.locator("main"), "To review").waitFor({ timeout: 15000 }).catch(() => {});
  check("review alone restores the plain tab icon", (await favicon.getAttribute("href")) === "/favicon.svg");
  const conversation = async () => (await page.locator("main").innerText()).replace(/\s+/g, " ");
  const before = await conversation();
  check("the conversation shows the prompt", before.includes("Add a health check endpoint"));
  // Hovering a message shows its copy button (hidden at rest on the desk).
  const copyButton = page.getByRole("button", { name: "Copy message" }).first();
  await copyButton.locator("xpath=ancestor::div[contains(@class,'group')][1]").hover();
  const copyOpacity = await copyButton.evaluate((el) => getComputedStyle(el).opacity);
  check("hovering a message shows its copy button", copyOpacity === "1", `(opacity ${copyOpacity})`);
  let replays = 0;
  let subscriptions = 0;
  const watchPlanner = (socket) => {
    if (new URL(socket.url()).pathname !== "/api/v1/ws") return;
    socket.on("framesent", ({ payload }) => {
      const frame = JSON.parse(payload);
      if (frame.op !== "subscribe" || frame.topic !== `session:${askId}`) return;
      subscriptions++;
      if (!frame.after_seq) replays++;
    });
  };
  page.on("websocket", watchPlanner);
  await page.reload();
  await desk.bodyHas("Add a health check endpoint", 15000);
  await page.waitForTimeout(800);
  check("the conversation is the same after a reload", (await conversation()) === before, `(${before.length} vs ${(await conversation()).length} chars)`);
  const readsAfterReload = replays;
  check("the planner subscribes to live events after reload", subscriptions > 0);
  await openFlow(page);
  await leadChat(page);
  await desk.bodyHas("The tests pass and the change is in calin-mock-notes.md.");
  check("reopening the planner from Flow uses its loaded conversation", replays === readsAfterReload && (await conversation()) === before);
  page.off("websocket", watchPlanner);

  // The agent has run and reported its window: the status bar shows its ring and countdown.
  const fiveHour = page.locator("footer").getByRole("img", { name: /^5 hour limit: \d+% used$/ });
  await fiveHour.waitFor({ timeout: 15000 }).catch(() => {});
  check("the status bar shows the 5 hour ring with its percentage inside", /^\d+$/.test(((await fiveHour.textContent().catch(() => "")) ?? "").trim()));
  check("and the time before it resets", /\d+ (h \d+|min)/.test(await page.locator("footer").innerText()));
  await desk.shot("status-bar");
  // The usage area groups the plan windows by runner (the mock's, in dry run) and has a refresh button.
  const mockGroup = page.locator("footer [data-provider=mock]");
  check(
    "the status bar has the mock runner's group: its mark, then the ring",
    (await mockGroup.isVisible()) && (await mockGroup.locator("svg[data-icon=runner-letter]").count()) === 1 && /^mock: 5-hour window \d+% used/.test((await mockGroup.getAttribute("aria-label")) ?? ""),
  );
  const refreshButton = page.locator("footer").getByRole("button", { name: "Refresh the usage" });
  const forced = page.waitForResponse((reply) => reply.url().includes("/usage/limits?fresh=true") && reply.status() === 200);
  await refreshButton.click();
  await forced;
  await page.waitForFunction(() => document.querySelector('footer button[aria-label="Refresh the usage"]')?.getAttribute("aria-busy") === null, null, { timeout: 15000 });
  check("the refresh button re-reads the limits and the group stays", (await mockGroup.isVisible()) && (await refreshButton.isEnabled()));
  check("the refresh button is a sibling of the usage link, not inside it", (await page.locator("footer a button").count()) === 0 && (await page.locator("footer a[data-usage-link]").count()) === 1);
  // The bar at 1280 and 1920 px, and the inbox on a phone: the plan's use is in the middle, with its
  // times, between the counts and the day's cost; nothing overlaps, nothing scrolls sideways.
  const barClear = (page) =>
    page.evaluate(() => {
      const bar = document.querySelector("footer");
      const usage = bar.querySelector("a[data-usage-link]").parentElement.getBoundingClientRect();
      const cost = bar.querySelector("a[data-usage-cost]").getBoundingClientRect();
      const counts = bar.querySelector("div").lastElementChild.getBoundingClientRect();
      const middle = (usage.left + usage.right) / 2;
      const times = [...bar.querySelectorAll("a[data-usage-link] [data-provider] > span > span")];
      // The machine item sits between the usage and the cost; `use` is the text that is
      // displayed, whichever length the bar's width picked.
      const memory = bar.querySelector("[data-memory]");
      const spot = memory?.getBoundingClientRect();
      return {
        use: memory?.innerText ?? "",
        placed: spot !== undefined && usage.right <= spot.left && spot.right <= cost.left,
        centred: Math.abs(middle - window.innerWidth / 2) <= 2,
        apart: counts.right <= usage.left && usage.right <= cost.left,
        timed: times.length > 0 && times.every((time) => time.getBoundingClientRect().width > 0),
        fits: bar.scrollWidth <= bar.clientWidth && document.documentElement.scrollWidth <= window.innerWidth + 1,
      };
    });
  // The processor's share, then the memory in use, its total and share, then the disk's space left, its size and share.
  const space = String.raw`\d+(\.\d)?( MB| GB)? \/ \d+(\.\d)? GB \(\d+%\)`;
  const allSizes = new RegExp(String.raw`^\d+%\s*·\s*${space}\s*·\s*${space}$`);
  const memorySizes = new RegExp(String.raw`^\d+%\s*·\s*${space}\s*·\s*\d+%$`);
  const sharesOnly = /^\d+%\s+\d+%\s+\d+%$/;
  for (const width of [1280, 1920]) {
    const wide = await open({ width, height: 800 }, `bar-${width}`, { paired: false });
    current = wide;
    await wide.page.goto(`${base}/new`);
    await wide.page.locator("footer [data-provider=mock]").waitFor({ timeout: 15000 });
    await wide.page.locator("footer [data-memory]").waitFor({ timeout: 15000 });
    const clear = await barClear(wide.page);
    check(`at ${width} px the usage sits in the middle with its times, between the counts and the cost`, clear.centred && clear.apart && clear.timed && clear.fits, JSON.stringify(clear));
    check(`at ${width} px the machine item shows ${width === 1280 ? "the memory's sizes and the disk's share" : "every size"} between the usage and the cost`, clear.placed && (width === 1280 ? memorySizes : allSizes).test(clear.use.trim()), JSON.stringify(clear));
    await wide.shot("status-bar");
    await wide.page.locator("footer [data-memory]").hover();
    const blocks = wide.page.locator("[role=tooltip] [data-reading]");
    await blocks.first().waitFor({ timeout: 5000 });
    const tip = await wide.page.locator("[role=tooltip]").evaluate((element) => {
      const { left, right, top, bottom } = element.getBoundingClientRect();
      return left >= 0 && top >= 0 && right <= window.innerWidth && bottom <= window.innerHeight && element.scrollWidth <= element.clientWidth;
    });
    check(`at ${width} px the machine's tooltip has a block for the processor, the memory and the disk, inside the window`, tip && (await blocks.evaluateAll((all) => all.map((one) => one.dataset.reading).join())) === "cpu,memory,disk");
    await wide.page.locator("[role=tooltip] [data-reading=disk]", { hasText: "Used by Calin (estimate)" }).waitFor({ timeout: 15000 });
    await wide.shot("machine-tooltip");
  }
  // Two real providers cannot run in dry run: the browser is given a made-up limits answer instead.
  const twoProviders = JSON.stringify(
    [["claude", 0.18, 0.53], ["codex", 0.85, 0.2]].map(([runner, five, seven]) => ({
      runner,
      reported_at: Date.now(),
      windows: [
        { name: "five_hour", used: five, resets_at: Date.now() + 163 * 60000, refused: false },
        { name: "seven_day", used: seven, resets_at: Date.now() + 2 * 86400000 + 5 * 3600000, refused: false },
      ],
    })),
  );
  for (const width of [1280, 1920]) {
    const two = await open({ width, height: 800 }, `two-${width}`, { paired: false });
    current = two;
    await two.page.route("**/usage/limits*", (route) => route.fulfill({ contentType: "application/json", body: twoProviders }));
    await two.page.goto(`${base}/new`);
    await two.page.locator("footer [data-provider=codex]").waitFor({ timeout: 15000 });
    await two.page.locator("footer [data-memory]").waitFor({ timeout: 15000 });
    const clear = await barClear(two.page);
    check(`with two providers at ${width} px the usage is still in the middle with its times`, clear.centred && clear.apart && clear.timed && clear.fits, JSON.stringify(clear));
    check(`with two providers at ${width} px the machine item shows ${width === 1280 ? "every share" : "every size"}, clear of the cost`, clear.placed && (width === 1280 ? sharesOnly : allSizes).test(clear.use.trim()), JSON.stringify(clear));
    await two.shot("status-bar");
  }
  const GB = 1024 ** 3;
  const growing = await open({ width: 1600, height: 800 }, "tooltip-grows", { paired: false });
  current = growing;
  let disk = { disk_free_bytes: null, disk_total_bytes: null };
  await growing.page.route("**/system/memory", (route) => route.fulfill({ contentType: "application/json", body: JSON.stringify({ server_bytes: GB, children_bytes: GB, children_count: 2, machine_used_bytes: 10 * GB, machine_total_bytes: 40 * GB, cpu_percent: 20, ...disk }) }));
  await growing.page.goto(`${base}/new`);
  await growing.page.locator("footer [data-memory]").focus();
  await growing.page.keyboard.press("Shift+Tab");
  await growing.page.keyboard.press("Tab");
  await growing.page.locator("[role=tooltip] [data-reading=memory]").waitFor({ timeout: 5000 });
  disk = { disk_free_bytes: 800 * GB, disk_total_bytes: 900 * GB };
  await growing.page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await growing.page.locator("[role=tooltip] [data-reading=disk]").waitFor({ timeout: 5000 });
  await growing.page.waitForTimeout(100);
  const bottoms = await growing.page.evaluate(() => [document.querySelector("[role=tooltip]").getBoundingClientRect().bottom, document.querySelector("footer [data-memory]").getBoundingClientRect().top]);
  check("the machine's tooltip opens from the keyboard and stays above the bar when a refresh adds a block", bottoms[0] <= bottoms[1], JSON.stringify(bottoms));
  const longest = JSON.stringify({ server_bytes: GB, children_bytes: GB, children_count: 100, machine_used_bytes: 99.9 * GB, machine_total_bytes: 99.9 * GB, cpu_percent: 100, disk_free_bytes: 1800 * GB, disk_total_bytes: 9999 * GB });
  for (const providers of [1, 2]) {
    const sweep = await open({ width: 1024, height: 800 }, `sweep-${providers}`, { paired: false });
    current = sweep;
    await sweep.page.route("**/system/memory", (route) => route.fulfill({ contentType: "application/json", body: longest }));
    if (providers === 2) await sweep.page.route("**/usage/limits*", (route) => route.fulfill({ contentType: "application/json", body: twoProviders }));
    await sweep.page.goto(`${base}/new`);
    await sweep.page.locator(`footer [data-provider=${providers === 2 ? "codex" : "mock"}]`).waitFor({ timeout: 15000 });
    await sweep.page.locator("footer [data-memory]").waitFor({ timeout: 15000 });
    const crowded = [];
    for (let width = 1056; width <= 2200; width += 8) {
      await sweep.page.setViewportSize({ width, height: 800 });
      const clear = await barClear(sweep.page);
      if (!clear.placed || !clear.fits) crowded.push([width, clear.use.replaceAll("\n", " ")]);
    }
    check(`with ${providers} provider(s) the longest machine item stays clear of the usage and the cost from 1056 to 2200 px`, crowded.length === 0, JSON.stringify(crowded));
  }
  const pinnedModel = "claude-opus-5-6";
  const claudeModels = [
    ["opus", "Opus 5.6"], ["fable", "Fable 5.2"], ["sonnet", "Sonnet 5.6"], ["haiku", "Haiku 5.5"],
    ["claude-opus-5-5", "Opus 5.5"], ["claude-sonnet-5-5", "Sonnet 5.5"], ["claude-fable-5-1", "Fable 5.1"],
    ["claude-haiku-4-5-20251001", "Haiku 4.5"], ["claude-sonnet-5", "Sonnet 5"], ["claude-opus-5", "Opus 5"],
    ["claude-fable-5", "Fable 5"], ["claude-opus-4-8", "Opus 4.8"], ["claude-opus-4-7", "Opus 4.7"],
    ["claude-opus-4-6", "Opus 4.6"], ["claude-sonnet-4-6", "Sonnet 4.6"],
    [pinnedModel, pinnedModel, 20], ["claude-fable-5-2", "claude-fable-5-2", 40],
    ["claude-sonnet-5-6", "claude-sonnet-5-6", 10], ["claude-haiku-5-5", "claude-haiku-5-5", 0.5],
    ["saga", "Saga 1", 15],
  ].map(([id, label, output_price]) => ({ id, label, description: "", default: id === "opus", output_price }));
  const claudeRunner = JSON.stringify([
    { id: "claude", default: true, signed_in: true, checked_at: Date.now(), problem: null, models: claudeModels },
  ]);
  for (const viewport of [PHONE, DESKTOP]) {
    const catalog = await open(viewport, `models-${viewport.width}`, { paired: false });
    current = catalog;
    await catalog.page.route("**/api/v1/runners", (route) => route.fulfill({ contentType: "application/json", body: claudeRunner }));
    await catalog.page.goto(`${base}/new`);
    const models = modelGroup(catalog.page).locator("[aria-pressed]");
    const fold = catalog.page.getByRole("button", { name: /^\d+ more$/ });
    await fold.waitFor({ timeout: 15000 });
    const labels = await models.allInnerTexts();
    check(`at ${viewport.width} px a new task offers the newest model of each family by price, an unheard-of one included`, labels.join() === "Default,Fable 5.2,Opus 5.6,Saga 1,Sonnet 5.6,Haiku 5.5" && (await fold.innerText()) === "15 more", labels.join());
    await catalog.shot("folded");
    const focusedText = () => catalog.page.evaluate(() => document.activeElement?.textContent);
    await fold.press("Enter");
    await catalog.page.keyboard.press("Tab");
    const next = await focusedText();
    check(`at ${viewport.width} px Tab goes from the opened fold to the first model it revealed`, next === "claude-fable-5-2", next);
    check(`at ${viewport.width} px the fold opens on every other model without sideways scroll`, (await models.count()) === claudeModels.length + 1 && !(await overflows(catalog.page)));
    await catalog.shot("open");
    const pick = models.filter({ hasText: pinnedModel });
    await pick.click();
    const focused = await focusedText();
    await fold.click();
    const kept = await models.allInnerTexts();
    check(`at ${viewport.width} px a model picked from the fold takes the focus, and stays in view once folded`, focused === pinnedModel && kept.length === 7 && kept[6] === pinnedModel && (await pick.getAttribute("aria-pressed")) === "true", `${focused} / ${kept.join()}`);
    await catalog.shot("chosen");
  }
  const inbox = await open(PHONE, "inbox-phone", { paired: false });
  current = inbox;
  await inbox.page.goto(`${base}/`);
  await inbox.page.locator("main [data-provider=mock]").waitFor({ timeout: 15000 });
  check("on a phone the inbox shows the usage area on its own line, with no sideways scroll", !(await overflows(inbox.page)) && (await inbox.page.locator("main button[aria-label='Refresh the usage']").isVisible()));
  await inbox.shot("usage");
  current = desk;
  // The agent's conversation shows how full its context is; the ring opens what fills it.
  const contextRing = page.locator("main").getByRole("img", { name: /^Context: \d+% used/ });
  await contextRing.waitFor({ timeout: 15000 }).catch(() => {});
  check("an agent's conversation shows its context ring with the percentage inside", /^\d+$/.test(((await contextRing.textContent().catch(() => "")) ?? "").trim()));
  check("and its size", /\d+k \/ \d+k/.test(await page.locator("main").innerText()));
  await page.locator("main").getByRole("button", { name: /\d+k \/ \d+k/ }).click();
  const contextCard = page.getByRole("dialog", { name: "Context" });
  await contextCard.waitFor({ timeout: 5000 }).catch(() => {});
  check("the ring opens what uses the context, with the messages' details", (await contextCard.innerText().catch(() => "")).includes("Messages") && (await contextCard.innerText().catch(() => "")).includes("Free space"));
  await desk.shot("context-popover");
  await page.keyboard.press("Escape");

  // Back and forward return exactly where the user was: the agent, the tool, the right panel.
  const conversationUrl = page.url();
  await page.getByRole("tablist", { name: "Task tools" }).getByRole("tab", { name: "Changes" }).click();
  await page.waitForURL(/\/changes/, { timeout: 10000 });
  await page.getByRole("tablist", { name: "Task details" }).getByRole("tab", { name: "Agents" }).click();
  await page.waitForURL(/panel=agents/, { timeout: 10000 });
  const changesUrl = page.url();
  await page.goBack();
  await page.goBack();
  await page.waitForURL(conversationUrl, { timeout: 10000 });
  check(
    "Back returns to the agent's conversation",
    page.url() === conversationUrl && (await page.getByRole("button", { name: "Allow once" }).count()) === 0 && (await conversation()).includes("Add a health check endpoint"),
    page.url(),
  );
  await page.goForward();
  await page.goForward();
  await page.waitForURL(changesUrl, { timeout: 10000 });
  check(
    "Forward returns to Changes with the Agents tab",
    (await page.getByRole("tablist", { name: "Task details" }).getByRole("tab", { name: "Agents" }).getAttribute("aria-selected")) === "true",
    page.url(),
  );

  // ---- A question from the agent, answered in the page.
  await page.goto(`${base}/new`);
  await what.fill("Which database should we use? demo: ask");
  await page.getByRole("group", { name: "Permissions" }).getByRole("button", { name: "Autonomous", exact: true }).click();
  await page.getByRole("button", { name: /^Start/ }).click();
  await page.waitForURL(/\/tasks\/[^/?]+/, { timeout: 15000 });
  const questionId = taskOf(page.url());
  await stateIcon(page, "Question").waitFor({ timeout: 20000 });
  check("a question parks the task, shown live", true);
  // A task just started moves to its lead's chat by itself.
  await page.waitForURL(/[?&]agent=/, { timeout: 15000 });
  const another = page.getByRole("textbox", { name: "Another answer" });
  await another.waitFor({ timeout: 20000 });
  // What waits for the user is pinned just above the message box, with a line in the conversation.
  const pinned = await page.locator('[data-part="waiting"]').evaluate((box) => {
    const card = box.querySelector('[data-part="question"]');
    const message = document.querySelector('textarea[aria-label^="Message "]');
    const bottom = box.getBoundingClientRect().bottom;
    return { card: card !== null, above: bottom <= message.getBoundingClientRect().top, visible: bottom <= window.innerHeight, marker: document.querySelector('[data-part="asked-below"]')?.textContent ?? "" };
  });
  check("a question that waits is pinned just above the message box, with a line where it was asked", pinned.card && pinned.above && pinned.visible && pinned.marker.includes("answer it below"), JSON.stringify(pinned));
  // The long option the agent wrote wraps inside the card: no button is wider than the card or
  // sticks out of it, and the long one takes more than one line.
  const optionBoxes = await page.getByRole("button", { name: /^The (simple|thorough|careful) way/ }).evaluateAll((buttons) => {
    const card = buttons[0].parentElement.parentElement.getBoundingClientRect();
    return buttons.map((button) => {
      const box = button.getBoundingClientRect();
      return { inside: box.left >= card.left - 0.5 && box.right <= card.right + 0.5, height: Math.round(box.height) };
    });
  });
  check("a long answer option wraps inside the question card", optionBoxes.length === 3 && optionBoxes.every((box) => box.inside) && optionBoxes[2].height > optionBoxes[0].height, JSON.stringify(optionBoxes));
  await desk.shot("question");
  await another.fill("Postgres, please:\n\n- **one** database\n- no cache yet");
  check("the answer box takes several lines", (await another.evaluate((box) => box.tagName)) === "TEXTAREA" && (await another.inputValue()).includes("\n"));
  await page.getByRole("button", { name: "Answer", exact: true }).click();
  check("the answer reaches the agent and the task moves on", (await settled(questionId, "review")) === "review");
  await desk.bodyHas("Postgres, please", 15000);
  check("the conversation keeps the answer", true);
  // The question stays as it was asked, with the answer under it, both drawn as Markdown.
  const answeredCard = page.locator('[data-part="question"]').filter({ hasText: "You answered" });
  await answeredCard.waitFor({ timeout: 10000 });
  check("an answered question keeps its text, with the formatted answer under it", (await answeredCard.innerText()).includes("Which way should I go") && (await answeredCard.locator('[data-part="answer"] li').count()) === 2 && (await answeredCard.locator('[data-part="answer"] strong').innerText()) === "one", await answeredCard.innerText());
  await desk.shot("question-answered");
  check("the desk console is clean", desk.errors.length === 0, JSON.stringify(desk.errors).slice(0, 300));

  // ---- What an agent does now: a long command stays open, and the graph, the Agents tab and the
  // conversation say which one and for how long; the server sends it on the graph and the team.
  await page.goto(`${base}/new`);
  await what.fill("Run the long build. demo: busy");
  await page.getByRole("group", { name: "Permissions" }).getByRole("button", { name: "Autonomous", exact: true }).click();
  await page.getByRole("button", { name: /^Start/ }).click();
  // A task just started moves to its lead's chat; the Flow tab is the way back to the graph.
  await page.waitForURL(/[?&]agent=/, { timeout: 15000 });
  await openFlow(page);
  const busyId = taskOf(page.url());
  const busyNode = page.locator('[data-node^="session:"]').first();
  await busyNode.getByText(/^Running sleep 600 · /).waitFor({ timeout: 20000 });
  check("a node of the graph says which tool the agent runs and for how long", true);
  const activeTime = (scope) => scope.locator('[data-part="active-time"]');
  const fitsLongDuration = (row, width) => row.evaluate((original, width) => {
    const copy = original.cloneNode(true);
    if (width) copy.style.width = `${width}px`;
    copy.querySelector('[data-part="active-time"]').textContent = "12 h 59 min";
    copy.querySelector('[aria-label="Stopped"]').textContent = "59 min ago";
    original.after(copy);
    const fits = copy.scrollWidth <= copy.clientWidth;
    copy.remove();
    return fits;
  }, width);
  const busyRow = page.getByRole("region", { name: "Current tasks" }).locator('a[aria-current="page"]').locator("..");
  const taskTime = activeTime(busyRow);
  const nodeTime = activeTime(busyNode);
  const clocks = [taskTime, nodeTime];
  const initialTimes = await Promise.all(clocks.map((clock) => clock.innerText()));
  // The graph view has no message box: Stop task is in the task header, and only once.
  check("on the graph view of a working task Stop task is in the header", (await page.getByRole("button", { name: "Stop task" }).count()) === 1 && (await page.locator('[data-part="composer"]').count()) === 0);
  await desk.shot("task-graph-stop");
  const busyTeam = (await api("GET", `/sessions/${busyId}/team`)).body;
  const busyActivity = busyTeam[0]?.activity;
  check(
    "the team the server sends carries the open tool, its start and the turn's start",
    busyActivity?.running?.title === "sleep 600" &&
      busyActivity.running.kind === "execute" &&
      busyActivity.open_tools === 1 &&
      typeof busyActivity.running.started_at === "number" &&
      typeof busyActivity.turn_started_at === "number" &&
      busyActivity.waiting_for.length === 0,
    JSON.stringify(busyActivity),
  );
  const busyGraph = (await api("GET", `/sessions/${busyId}/graph`)).body;
  check(
    "the graph's agent node carries the same activity",
    busyGraph.nodes.some((node) => node.activity?.running?.title === "sleep 600"),
  );
  const tick = await busyNode.getByText(/^Running sleep 600 · /).innerText();
  await page.waitForFunction(
    (before) => document.querySelector('[data-node^="session:"]')?.textContent.includes("Running sleep 600") && !document.querySelector('[data-node^="session:"]').textContent.includes(before),
    tick,
    { timeout: 20000 },
  ).catch(() => {});
  check(
    "the duration on the node ticks without a reload",
    (await busyNode.getByText(/^Running sleep 600 · /).innerText()) !== tick,
    tick,
  );
  await desk.shot("agent-activity");
  const liveTimes = await Promise.all(clocks.map(async (clock, i) => {
    await clock.filter({ hasNotText: initialTimes[i] }).waitFor({ timeout: 15000 });
    return clock.innerText();
  }));
  check("active time advances in the task list and on the graph", liveTimes.every((text) => /[1-9]/.test(text)), liveTimes.join(", "));
  await page.goto(`${base}/tasks/${busyId}?panel=agents`);
  await page.getByRole("region", { name: "Task details" }).getByText(/^Running sleep 600 · /).waitFor({ timeout: 15000 }).catch(() => {});
  check(
    "the Agents tab says the same under the agent's state",
    (await page.getByText(/^Running sleep 600 · /).count()) > 0,
  );
  await leadChat(page);
  await page.locator('[data-part="running-for"]').first().waitFor({ timeout: 15000 });
  check(
    "the conversation shows a running tool's elapsed time",
    /^Running… .*\d+ s$/.test((await page.locator('[data-part="running-for"]').first().innerText()).trim()),
  );
  await page.getByRole("button", { name: "Interrupt the turn" }).click();
  check("interrupting the turn ends the long command", (await settled(busyId, "review", "waiting", "failed")) !== "running");
  await page.reload();
  const chatTime = await activeTime(page.locator('[data-part="agent-header"]')).innerText();
  check("the chat and task list agree on active time after a single agent stops and the page reloads", /[1-9]/.test(chatTime) && chatTime === await taskTime.innerText(), chatTime);
  check("a long task duration fits in a 182 px task row", await fitsLongDuration(busyRow, 182));

  // ---- Work left in the background: the turn is over (status review), but a command still runs,
  // so the task stays "working" until the command ends. (The mock's command runs for 5 seconds.)
  const backgroundId = await startTask("Start the build in the background. demo: background");
  const attentionOf = async () => (await api("GET", `/sessions/${backgroundId}`)).body.session.attention;
  check("a turn that left a command running reaches review", (await settled(backgroundId, "review")) === "review");
  check("the task still works while the background command runs", (await attentionOf()) === "working", await attentionOf());
  await page.goto(`${base}/tasks/${backgroundId}`);
  await stateIcon(page.locator("main"), "Working").waitFor({ timeout: 3000 }).catch(() => {});
  check("the task page shows it working, not to review", (await stateIcon(page.locator("main"), "Working").count()) > 0);
  // The strip above the message box of the lead's chat says what runs in the background, while it runs.
  await leadChat(page);
  const strip = page.getByRole("button", { name: /^Background activity: / });
  const stripRows = page.getByRole("list", { name: "Background activity" }).getByRole("listitem");
  const stripSaid = await strip.waitFor({ timeout: 3000 }).then(() => strip.innerText(), () => "");
  check("the strip above the message box counts the background work, folded",
    stripSaid.trim() === "1 command in background" && (await strip.getAttribute("aria-expanded")) === "false" && (await stripRows.count()) === 0, stripSaid);
  await page.screenshot({ path: join(shots, "desk-chat-background.png") });
  await strip.click();
  await stripRows.first().waitFor({ timeout: 2000 }).catch(() => {});
  const commandRow = await stripRows.allInnerTexts();
  check("unfolded, it names the command and how long it runs, with no link",
    commandRow.length === 1 && /^command[^]* s$/.test(commandRow[0].trim()) && (await stripRows.getByRole("link").count()) === 0, commandRow.join(" | "));
  await page.setViewportSize(PHONE);
  await page.getByRole("navigation", { name: "Sections" }).waitFor({ timeout: 5000 });
  let stripBox = null;
  for (let i = 0; i < 20 && !(stripBox?.width >= 44); i++) {
    if (i > 0) await page.waitForTimeout(100);
    stripBox = await strip.boundingBox({ timeout: 1500 }).catch(() => null);
  }
  check("on a phone the strip's button is at least 44 px and nothing scrolls sideways",
    stripBox?.width >= 44 && stripBox.height >= 44 && stripBox.x + stripBox.width <= PHONE.width && !(await overflows(page)), JSON.stringify(stripBox));
  await page.setViewportSize(DESKTOP);
  let backgroundEnded = false;
  for (let i = 0; i < 80 && !backgroundEnded; i++) {
    backgroundEnded = (await attentionOf()) === "review";
    if (!backgroundEnded) await new Promise((r) => setTimeout(r, 250));
  }
  check("it is to review once the command has ended", backgroundEnded);
  await stateIcon(page.locator("main"), "To review").waitFor({ timeout: 15000 }).catch(() => {});
  check("the task page follows", (await stateIcon(page.locator("main"), "To review").count()) > 0);

  check("nothing is left above the message box once the command has ended", (await strip.count()) === 0);

  // ---- A lead that dispatched agents: the strip, still unfolded, lists them with the task's step.
  // Each child asks before its edit, so the team stays as it is until it is answered.
  const teamId = await startTask("Ship the export demo: orchestrate demo: steps", [], "ask");
  await page.goto(`${base}/tasks/${teamId}`);
  await leadChat(page);
  const teamChat = page.url();
  const askingRows = stripRows.filter({ hasText: "Needs you" });
  await askingRows.nth(1).waitFor({ timeout: 20000 }).catch(() => {});
  const teamRows = await stripRows.allInnerTexts();
  check("the strip lists each dispatched agent, waiting for the user",
    teamRows.length === 2 && ["part A", "part B"].every((part) => teamRows.some((row) => row.includes(part) && row.includes("Needs you"))), teamRows.join(" | "));
  // The lead moves on to step 2 after it dispatched both agents.
  const stepUnderWay = page.locator('[data-part="activity-step"]');
  await stepUnderWay.filter({ hasText: "Step 2" }).waitFor({ timeout: 20000 }).catch(() => {});
  const teamStep = await stepUnderWay.innerText({ timeout: 2000 }).catch(() => "");
  check("the strip names the task's step under way", /^Step 2 of 3: Implement/.test(teamStep), teamStep);
  await desk.shot("chat-strip-team");
  for (const part of ["part A", "part B"]) {
    await stripRows.filter({ hasText: part }).getByRole("link").click();
    await allowOnce.first().waitFor({ timeout: 20000 });
    await allowOnce.first().click();
    await allowOnce.first().waitFor({ state: "detached", timeout: 20000 });
    await page.goto(teamChat);
  }
  await strip.waitFor({ state: "detached", timeout: 15000 }).catch(() => {});
  check("each row opened its agent's chat, and once answered there the agents left the strip", (await strip.count()) === 0);
  await settled(teamId, "review");

  // ---- A usage limit: the task waits, says when it continues, and continues by itself; one told
  // to wait for the user stays waiting. (The mock's window resets after CALIN_MOCK_LIMIT_RESET_MS.)
  const atLimit = page.getByRole("checkbox", { name: "Continue when usage is back" });
  await page.goto(`${base}/new`);
  await what.fill("Refactor the parser. demo: limit");
  check(
    "a new task continues at a usage limit unless told otherwise",
    await atLimit.isChecked(),
  );
  await desk.shot("new-task-limit");
  await page.getByRole("button", { name: /^Start/ }).click();
  await page.waitForURL(/\/tasks\/[^/?]+/, { timeout: 15000 });
  const limitId = taskOf(page.url());
  check("a task that runs out of its allowance waits", (await settled(limitId, "waiting")) === "waiting");
  await leadChat(page);
  await page.getByText(/Continues automatically at/).waitFor({ timeout: 15000 });
  await desk.shot("limit-waiting");
  check("it continues by itself once the limit has reset", (await settled(limitId, "review")) === "review");
  await desk.bodyHas("Usage is back: continued automatically.", 15000);
  check("the conversation says it continued by itself", true);

  await page.goto(`${base}/new`);
  await what.fill("Refactor the parser again. demo: limit");
  await atLimit.uncheck();
  await page.getByRole("button", { name: /^Start/ }).click();
  await page.waitForURL(/\/tasks\/[^/?]+/, { timeout: 15000 });
  const waitingId = taskOf(page.url());
  check("a task told to wait for the user waits on the limit", (await settled(waitingId, "waiting")) === "waiting");
  check(
    "its setting is off on the server",
    (await api("GET", `/sessions/${waitingId}`)).body.session.auto_resume === false,
  );
  await leadChat(page);
  await page.getByText("Automatic resume is off for this task.").waitFor({ timeout: 15000 });
  await desk.shot("limit-waiting-off");
  // Past the mock's reset and the margin: a task armed would have continued by now.
  await new Promise((r) => setTimeout(r, 6000));
  check(
    "it is still waiting after the limit reset",
    (await api("GET", `/sessions/${waitingId}`)).body.session.status === "waiting",
  );
  await page.getByRole("button", { name: /^Resume now/ }).first().click();
  check("Resume now still continues it", (await settled(waitingId, "review")) === "review");

  // ---- The advisor: off unless the task turns it on, and changeable from the Info panel. The mock
  // runner has no advisor, so this checks the page and the session field, not an agent's tools.
  const advisorChoice = (scope) => scope.getByRole("checkbox", { name: "Advisor for the main agent" });
  await page.goto(`${base}/new`);
  await what.fill("Tidy the readme");
  check("a new task has the advisor off", !(await advisorChoice(page).isChecked()));
  await advisorChoice(page).scrollIntoViewIfNeeded();
  await desk.shot("new-task-advisor");
  await advisorChoice(page).check();
  await page.getByRole("button", { name: /^Start/ }).click();
  await page.waitForURL(/\/tasks\/[^/?]+/, { timeout: 15000 });
  const advisorId = taskOf(page.url());
  check("the choice is on the session", (await api("GET", `/sessions/${advisorId}`)).body.session.advisor === true);
  const infoPanel = page.locator("aside[aria-label=\"Task details\"]");
  await page.getByRole("tablist", { name: "Task details" }).getByRole("tab", { name: "Info" }).click();
  // The Options section is folded until the user opens it.
  const options = infoPanel.locator('section[aria-label="Options"]');
  await options.waitFor({ timeout: 15000 });
  check("the Options section is the first of the Info panel and folded", (await options.getByRole("button").first().getAttribute("aria-expanded")) === "false" && (await infoPanel.locator("section").first().getAttribute("aria-label")) === "Options");
  await options.getByRole("button").first().click();
  await advisorChoice(infoPanel).waitFor({ timeout: 15000 });
  check(
    "the Info panel shows it on, and when a change applies",
    (await advisorChoice(infoPanel).isChecked()) &&
      (await infoPanel.innerText()).includes("applies from the main agent's next start"),
  );
  await advisorChoice(infoPanel).uncheck();
  for (let tries = 0; tries < 150 && (await api("GET", `/sessions/${advisorId}`)).body.session.advisor !== false; tries++) await new Promise((r) => setTimeout(r, 100));
  check("turning it off is recorded on the server", (await api("GET", `/sessions/${advisorId}`)).body.session.advisor === false);
  await options.scrollIntoViewIfNeeded();
  await desk.shot("info-options");
  const advised = (await api("PUT", `/sessions/${advisorId}/advisor`, { enabled: true })).status;
  check("the route turns it on again", advised === 204, String(advised));

  const checklistId = await startTask("Verify the export. demo: checklist");
  await settled(checklistId, "review");
  await page.goto(`${base}/tasks/${checklistId}`);
  await page.getByRole("tablist", { name: "Task details" }).getByRole("tab", { name: "Info" }).click();
  const checklist = page.locator('section[aria-label="To do"]');
  const exportSteps = page.locator('section[aria-label="Steps"]');
  const buildPreview = checklist.getByRole("checkbox", { name: /Build preview/ });
  const openPreview = checklist.getByRole("checkbox", { name: /Open preview/ });
  const checkRows = checklist.getByRole("checkbox", { name: /Check exported rows/ });
  const itemColor = (locator) => locator.evaluate((el) => getComputedStyle(el).color);
  const blockedColor = await itemColor(exportSteps.getByText("needs you", { exact: true }));
  check("the lead's completed item is read-only", await buildPreview.isChecked() && await buildPreview.isDisabled());
  check("both manual blockers share the waiting step's color",
    await itemColor(checklist.getByText("Open preview", { exact: true })) === blockedColor &&
    await itemColor(checklist.getByText("Check exported rows", { exact: true })) === blockedColor);
  await desk.shot("manual-checklist");
  const tickManual = async (item) => {
    const saved = page.waitForResponse((response) =>
      response.url().endsWith(`/sessions/${checklistId}/todo`) && response.request().method() === "PUT");
    await item.click();
    check("Calin saves the manual check", (await saved).status() === 204);
  };
  await tickManual(openPreview);
  await page.setViewportSize(PHONE);
  await page.reload();
  await openPreview.waitFor({ timeout: 15000 });
  check("the first check survives reload on a phone and the step still waits",
    await openPreview.isChecked() && !(await checkRows.isChecked()) && (await exportSteps.innerText()).includes("needs you"));
  await checkRows.scrollIntoViewIfNeeded();
  check("the checklist fits the phone", !(await overflows(page)));
  await desk.shot("manual-checklist-phone");
  await tickManual(checkRows);
  await exportSteps.getByText(/^running/).waitFor({ timeout: 15000 });
  check("the last check unblocks the step live", await checkRows.isChecked() && !(await exportSteps.innerText()).includes("needs you"));
  await page.setViewportSize(DESKTOP);
  await leadChat(page);
  await desk.bodyHas("running the test suite to see where things stand", 15000);
  check("the lead runs a new turn after the final check", (await settled(checklistId, "review")) === "review");

  // ---- A message sent while the agent works reaches it in the turn that runs, as in Claude Code.
  const liveId = await startTask("Tidy the logging");
  const extra = "Also keep the debug lines.";
  const said = await api("POST", `/sessions/${liveId}/messages`, { text: extra });
  check("a message sent while the agent works is taken", said.status === 202, String(said.status));
  await settled(liveId, "review");
  // The mock reports 1200 tokens a turn: one turn means the message did not get one of its own.
  const liveLead = (await api("GET", `/sessions/${liveId}`)).body.agents.find((a) => a.role === "lead");
  await page.goto(`${base}/tasks/${liveId}`);
  await leadChat(page);
  await desk.bodyHas(`Noted: "${extra}"`, 15000);
  check(
    "it is answered within that turn, and its card no longer says Queued",
    liveLead?.tokens_in === 1200 && (await page.locator('[data-part="queued"]').count()) === 0,
    JSON.stringify(liveLead),
  );

  // ---- A queued message taken back, as in Claude Code: while the agent writes (no tool call
  // runs) Calin holds a message sent to it, and Arrow up in the empty box takes it back to edit.
  const ponderId = await startTask("Think the plan over. demo: ponder");
  await page.goto(`${base}/tasks/${ponderId}`);
  await agentLink(page).click();
  const ponderBox = page.getByRole("combobox", { name: /^Message / });
  await ponderBox.waitFor({ timeout: 15000 });
  await desk.bodyHas("Thinking it over", 15000);
  await ponderBox.fill("Use the old parser.");
  await page.getByRole("button", { name: "Send", exact: true }).click();
  const queuedNote = page.locator('[data-part="queued"]');
  await queuedNote.waitFor({ timeout: 15000 });
  check(
    "a message sent while the agent writes is queued, with a button to edit it",
    (await queuedNote.innerText()).startsWith("Queued: delivered when the agent finishes its current step") &&
      (await page.getByRole("button", { name: "Edit this queued message" }).count()) === 1,
    await queuedNote.innerText(),
  );
  await desk.shot("edit-queued");
  const boxValue = () => page.evaluate(() => {
    const box = document.querySelector('textarea[aria-label^="Message "]');
    return { value: box?.value, caret: box?.selectionStart };
  });
  await ponderBox.focus();
  await page.keyboard.press("ArrowUp");
  await page.waitForFunction(() => document.querySelector('textarea[aria-label^="Message "]')?.value === "Use the old parser.", null, { timeout: 15000 }).catch(() => {});
  await queuedNote.waitFor({ state: "detached", timeout: 15000 }).catch(() => {});
  const takenBack = await boxValue();
  check(
    "Arrow up in the empty box puts the queued message back in it, caret at the end, and it leaves the conversation",
    takenBack.value === "Use the old parser." &&
      takenBack.caret === takenBack.value.length &&
      (await page.locator("[data-own]", { hasText: "Use the old parser." }).count()) === 0,
    JSON.stringify(takenBack),
  );
  await desk.shot("edit-queued-restored");
  await switchModel(page);
  await ponderBox.fill("Use the new parser.");
  await page.getByRole("button", { name: "Send", exact: true }).click();
  await queuedNote.waitFor({ timeout: 15000 });
  // The turn ends: what Calin held starts the next one.
  await page.getByRole("button", { name: "Interrupt the turn" }).click();
  check("the edited message runs once the turn ends", (await settled(ponderId, "review")) === "review");
  check("the queued message runs on the newly selected model", (await api("GET", `/sessions/${ponderId}`)).body.agents[0].model === second.id);
  await desk.bodyHas('You asked: "Use the new parser."', 15000);
  check(
    "the agent gets the edited text only",
    !(await page.locator("main").innerText()).includes("Use the old parser.") &&
      (await page.locator("[data-own]", { hasText: "Use the new parser." }).count()) === 1,
  );

  await ponderBox.fill("Keep ```fn parse()``` and **this**:\n```first line\nsecond line``` please");
  await page.getByRole("button", { name: "Send", exact: true }).click();
  await desk.bodyHas('You asked: "Keep', 15000);
  const typed = page.locator("[data-own]", { hasText: "fn parse()" });
  check(
    "my own message is drawn as Markdown, with text between triple backticks as code",
    (await typed.locator("p code").allInnerTexts()).join() === "fn parse()" &&
      (await typed.locator("strong").innerText()) === "this" &&
      (await typed.locator("pre").innerText()).trim().split(/\n+/).join("|") === "first line|second line" &&
      !(await typed.innerText()).includes("```"),
    await typed.innerText(),
  );
  await typed.scrollIntoViewIfNeeded();
  await desk.shot("own-message-code");
  await settled(ponderId, "review");

  // ---- A file attached from the message box of a resting task: staged, sent with no text, shown
  // under the message, and served by the session's attachment route.
  const clipId = await startTask("Tidy the readme");
  await settled(clipId, "review");
  await page.goto(`${base}/tasks/${clipId}`);
  await leadChat(page);
  const message = page.getByRole("combobox", { name: /^Message / });
  await message.waitFor({ timeout: 15000 });
  await message.fill("Use $e2");
  await skillOption(page).waitFor();
  await desk.shot("chat-skills");
  await message.press("Enter");
  check("Enter inserts a skill in chat with its dollar prefix", (await message.inputValue()) === "Use $e2e-skill ");
  await message.fill("");
  await page.getByLabel("Choose files to attach").setInputFiles({ name: "notes.txt", mimeType: "text/plain", buffer: Buffer.from("remember the milk\n") });
  const chips = page.getByRole("list", { name: "Attached files" });
  await chips.getByText("notes.txt").waitFor({ timeout: 15000 });
  await chips.getByText("18 B").waitFor({ timeout: 15000 });
  await desk.shot("composer-attached");
  const composerTools = page.locator('[data-part="composer"] [data-part="composer-tools"]');
  const modelButton = composerTools.getByRole("button", { name: /^model: / });
  await composerTools.getByRole("button", { name: /^effort: / }).waitFor({ timeout: 15000 });
  const toolNames = await composerTools.locator("button").evaluateAll((els) => els.map((el) => el.getAttribute("aria-label") ?? el.textContent.trim()));
  check("the message box offers attachment, model and effort before Send", toolNames[0] === "Attach a file" && /^model: /.test(toolNames[1]) && /^effort: /.test(toolNames[2]) && toolNames.at(-1) === "Send", JSON.stringify(toolNames));
  check("the effort and Stop task are in the tool row only, Stop never twice", (await page.getByRole("button", { name: /^effort: / }).count()) === 1 && (await page.getByRole("button", { name: "Stop task" }).count()) === (await composerTools.getByRole("button", { name: "Stop task" }).count()));
  await desk.shot("task-message-box");
  const beforeSwitch = (await api("GET", `/sessions/${clipId}`)).body.agents[0];
  await switchModel(page);
  await page.getByRole("button", { name: "Send", exact: true }).click();
  const sentFile = page.locator('[data-part="attachments"] a', { hasText: "notes.txt" });
  await sentFile.waitFor({ timeout: 15000 });
  check("a file attached from the message box with no text shows under the message and clears the chips", (await chips.count()) === 0);
  const attachHref = await sentFile.getAttribute("href");
  check(
    "its link is the session's attachment route, which serves the file",
    attachHref?.startsWith(`/api/v1/sessions/${clipId}/attachments/`) === true &&
      (await (await page.request.get(`${base}${attachHref}`)).text()) === "remember the milk\n",
    String(attachHref),
  );
  await settled(clipId, "review");
  const afterSwitch = (await api("GET", `/sessions/${clipId}`)).body.agents[0];
  check(
    "the next message uses the selected model in the same conversation with the same effort",
    beforeSwitch.model !== second.id && afterSwitch.model === second.id && beforeSwitch.native_session_id !== null &&
      afterSwitch.native_session_id === beforeSwitch.native_session_id && afterSwitch.effort === beforeSwitch.effort,
  );
  const talk = page.url();
  await page.goto(`${base}/settings`);
  await page.goto(talk);
  await page.locator('[data-part="attachments"] a', { hasText: "notes.txt" }).waitFor({ timeout: 15000 });
  check("after a reload the message still lists its file", (await page.locator('[data-part="attachments"] a', { hasText: "notes.txt" }).count()) === 1);
  await modelButton.waitFor({ timeout: 15000 });
  check("the model choice survives a reload", (await modelButton.innerText()).includes(second.label));
  await modelButton.click();
  const resetModel = page.waitForResponse((response) => response.url().endsWith(`/sessions/${clipId}/model`) && response.request().method() === "PUT");
  await modelGroup(page).getByRole("button", { name: /default/i }).click();
  check("the runner default can be restored", (await resetModel).status() === 204);
  await page.reload();
  await modelButton.waitFor({ timeout: 15000 });
  check("the picker remembers default even while the last reply used another model", (await modelButton.innerText()).includes("default"));

  // ---- A task with two repos: changes and a line comment, the editor, a terminal.
  const workId = await startTask("Tidy the notes", [alpha, beta]);
  await settled(workId, "review");
  const workDetail = (await api("GET", `/sessions/${workId}`)).body;
  const alphaWt = workDetail.repos.find((r) => r.name === "alpha-svc");
  const tools = await open(DESKTOP, "tools");
  current = tools;
  page = tools.page;
  await page.goto(`${base}/tasks/${workId}/changes`);
  // The mock edits a notes file in its first repo.
  const changed = (await api("GET", `/sessions/${workId}/changes`)).body;
  const firstFile = changed.flatMap((r) => r.files.map((f) => ({ repo: r.repo_name ?? r.name, path: f.path })))[0];
  check("the agent's edit is a change of the task", firstFile !== undefined, JSON.stringify(changed).slice(0, 200));
  // Measured against the commit the task started from while the repo has no remote; against the
  // branch a pull request would target once it has one (the panel names it).
  check("without a remote the changes name no target branch", changed.every((r) => !r.target));
  const alphaGit = (...args) => execFileSync("git", ["-C", alpha.path, ...args], { stdio: "ignore" });
  alphaGit("branch", "release/review");
  alphaGit("remote", "add", "origin", "https://example.invalid/alpha-svc.git");
  const withRemote = (await api("GET", `/sessions/${workId}/changes`)).body;
  check("with a remote the API names the target", withRemote[0].target === "main", JSON.stringify(withRemote).slice(0, 300));
  await page.reload();
  await tools.bodyHas("Changes against main (no pull request yet)", 15000);
  const compare = (name) => page.getByRole("combobox", { name: `Compare ${name} against` });
  await compare("beta-web").selectOption("main");
  await compare("alpha-svc").selectOption("release/review");
  await page.locator("main").getByText("Changes against release/review").waitFor();
  await page.reload();
  await page.locator("main").getByText("Changes against release/review").waitFor();
  check("Changes remembers a separate comparison for the clean repo", await compare("beta-web").inputValue() === "main");
  await compare("alpha-svc").selectOption("");
  await page.locator("main").getByText("Changes against main (no pull request yet)").waitFor();
  check("Automatic restores the default without resetting the other repo", await compare("beta-web").inputValue() === "main");
  alphaGit("remote", "remove", "origin");
  const fileName = firstFile.path.split("/").pop();
  await page.getByText(fileName, { exact: false }).first().click();
  await page.waitForURL(/[?&]file=/, { timeout: 10000 });
  const addedLine = page.locator("main button.bg-diff-added-bg, main button:has-text('+')").first();
  await addedLine.waitFor({ timeout: 15000 });
  check("a file's diff opens in the address", new URL(page.url()).searchParams.get("file")?.endsWith(firstFile.path));
  await addedLine.click();
  await page.getByRole("textbox", { name: "Comment on this line" }).fill("Please explain this line.");
  await page.getByRole("button", { name: "Add comment" }).click();
  await tools.shot("line-comment");
  const sendReview = async (view) => {
    const main = view.page.getByRole("main");
    check("Changes has no recipient picker", await main.getByText("Send to", { exact: true }).count() === 0);
    await main.getByRole("button", { name: "Send 1 comment", exact: true }).click();
    await view.bodyHas("You · sent to planner", 15000);
  };
  await sendReview(tools);
  await page.goto(`${base}/tasks/${workId}?agent=${workDetail.agents[0].id}`);
  const commented = await tools.bodyHas("Please explain this line.", 15000).then(() => true, () => false);
  check("a line comment reaches the agent's conversation as a message", commented);
  await settled(workId, "review");

  // While the user is elsewhere the conversation goes on: back in it, a mark shows where the
  // last visit ended, the view stays at the end, and a pill offers a jump to the mark.
  const agentChat = `${base}/tasks/${workId}?agent=${workDetail.agents[0].id}`;
  const newMark = page.getByRole("separator", { name: "New since your last visit" });
  const jumpPill = page.getByRole("button", { name: "Jump to new messages", exact: true });
  const dismissPill = page.getByRole("button", { name: "Dismiss new messages mark", exact: true });
  /** Leaves the conversation, has the agent answer three messages meanwhile, and comes back. */
  async function awayAndBack(text) {
    await page.goto(`${base}/tasks/${workId}/changes`);
    await tools.bodyHas("calin-mock-notes.md", 15000);
    for (let i = 1; i <= 3; i++) {
      const more = await api("POST", `/sessions/${workId}/messages`, { text: `${text} ${i}` });
      if (more.status >= 300) throw new Error(`the message was refused: ${more.status}`);
    }
    // The agent answers all three before the user is back: a list still growing under the eyes
    // would show the mark on screen for a moment, which is a mark seen.
    await page.waitForTimeout(1000);
    await settled(workId, "review");
    await page.goto(agentChat);
    return newMark.waitFor({ timeout: 15000 }).then(() => true, () => false);
  }
  /** Whether the New mark is inside the conversation's list (the scroller on a desk). */
  const markOnScreen = () =>
    newMark.evaluate((mark) => {
      const box = mark.getBoundingClientRect();
      const list = mark.parentElement.getBoundingClientRect();
      return box.bottom > list.top && box.top < list.bottom;
    });
  check("back in a conversation, a New mark shows where the last visit ended", await awayAndBack("From elsewhere"));
  await settled(workId, "review");
  check(
    "the view stays at the end, with a Jump to new pill, while the mark is off screen",
    (await jumpPill.waitFor({ timeout: 15000 }).then(() => true, () => false)) && !(await markOnScreen()),
  );
  await tools.shot("new-mark");
  await page.screenshot({ path: join(shots, "desk-jump-to-new.png") });
  await jumpPill.click();
  await page.waitForFunction(() => document.querySelector('[data-part="new-mark"]')?.getBoundingClientRect().top < window.innerHeight / 2);
  check(
    "the pill scrolls the mark into view and goes",
    (await markOnScreen()) && (await jumpPill.count()) === 0 && (await newMark.count()) === 1,
  );
  // At the mark the user is away from the end: both pills' places, with only Bottom left.
  const bottomPill = page.getByRole("button", { name: "Go to the bottom", exact: true });
  /**
   * Waits until the conversation is at its end: the list holding the mark scrolls on a desk, the
   * page's main part on a phone. The app goes to the end on the next frame, so a list already at
   * its end before the click is not yet the end the click asked for.
   */
  const untilAtEnd = async (scroller) => {
    await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))));
    await page.waitForFunction((scroller) => {
      const list = scroller === "main" ? document.querySelector("main") : document.querySelector('[data-part="new-mark"]').parentElement;
      return list.scrollTop > 0 && list.scrollHeight - list.scrollTop - list.clientHeight <= 40;
    }, scroller);
  };
  check("away from the end, a Bottom pill shows", await bottomPill.waitFor({ timeout: 10000 }).then(() => true, () => false));
  await page.screenshot({ path: join(shots, "desk-go-to-bottom.png") });
  await bottomPill.click();
  await untilAtEnd("list");
  await page.waitForTimeout(300);
  check("the Bottom pill goes to the end and goes away", (await bottomPill.count()) === 0);
  // Scrolling the mark away again does not bring the pill back.
  // (On a desk the list holding the mark is the scroller.)
  await page.evaluate(() => (document.querySelector('[data-part="new-mark"]').parentElement.scrollTop = 1e6));
  await page.waitForTimeout(500);
  check("once the mark was seen, the pill does not come back", (await jumpPill.count()) === 0);

  // The cross removes the mark and goes back to the end; on a phone both targets are 44 px.
  await page.setViewportSize(PHONE);
  check("a new visit shows the mark again", await awayAndBack("Once more"));
  await settled(workId, "review");
  await jumpPill.waitFor({ timeout: 15000 });
  const [jumpBox, dismissBox, textbox] = await Promise.all([
    jumpPill.boundingBox(),
    dismissPill.boundingBox(),
    page.locator('textarea[aria-label^="Message "]').boundingBox(),
  ]);
  check(
    "on a phone both targets of the pill are 44 px and it leaves the message box free",
    jumpBox.height >= 44 && jumpBox.width >= 44 && dismissBox.height >= 44 && dismissBox.width >= 44 && jumpBox.y + jumpBox.height <= textbox.y && !(await overflows(page)),
    JSON.stringify({ jumpBox, dismissBox, textbox }),
  );
  await page.screenshot({ path: join(shots, "phone-jump-to-new.png") });
  await dismissPill.click();
  await untilAtEnd("main");
  check(
    "the cross removes the mark and the pill, and goes to the end",
    (await newMark.count()) === 0 && (await jumpPill.count()) === 0 && (await dismissPill.count()) === 0,
  );
  // Away from the end a Bottom pill shows, a 44 px target on a phone; it goes back to the end.
  await page.evaluate(() => (document.querySelector("main").scrollTop = 0));
  const bottomShown = await bottomPill.waitFor({ timeout: 10000 }).then(() => true, () => false);
  const bottomBox = bottomShown ? await bottomPill.boundingBox() : { height: 0, width: 0 };
  check("on a phone, away from the end, a 44 px Bottom pill shows", bottomShown && bottomBox.height >= 44 && bottomBox.width >= 44 && !(await overflows(page)), JSON.stringify(bottomBox));
  await page.screenshot({ path: join(shots, "phone-go-to-bottom.png") });
  await bottomPill.click();
  await untilAtEnd("main");
  await page.waitForTimeout(300);
  check("on a phone the Bottom pill goes to the end and goes away", (await bottomPill.count()) === 0);
  await page.setViewportSize(DESKTOP);
  await settled(workId, "review");

  // The editor: a save reaches the worktree; a file changed on disk meanwhile is never overwritten
  // without a click.
  await page.goto(`${base}/tasks/${workId}/editor?file=alpha-svc/README.md`);
  const code = page.locator(".cm-content").first();
  await code.waitFor({ timeout: 15000 });
  await tools.bodyHas("alpha service", 15000);
  await code.click();
  await page.keyboard.press("Control+End");
  await page.keyboard.type("Saved from the editor.\n");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  const readme = async () =>
    (await api("GET", `/sessions/${workId}/repos/${alphaWt.id}/file?path=README.md`)).body?.text ?? "";
  let saved = false;
  for (let i = 0; i < 40 && !saved; i++) {
    saved = (await readme()).includes("Saved from the editor.");
    if (!saved) await new Promise((r) => setTimeout(r, 250));
  }
  check("a save from the editor reaches the worktree", saved);
  // As an agent would: a write from the version on disk.
  const onDisk = (await api("GET", `/sessions/${workId}/repos/${alphaWt.id}/file?path=README.md`)).body;
  const agentWrite = await api("PUT", `/sessions/${workId}/repos/${alphaWt.id}/file?path=README.md`, {
    text: "# alpha service\nChanged by the agent.\n",
    expected_hash: onDisk.hash,
  });
  if (agentWrite.status !== 200) throw new Error(`the agent's write failed: ${JSON.stringify(agentWrite.body)}`);
  await code.click();
  await page.keyboard.press("Control+End");
  await page.keyboard.type("Mine.\n");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  const conflict = page.getByRole("alert").filter({ has: page.getByRole("button", { name: "Overwrite" }) });
  const warned = await conflict.waitFor({ timeout: 10000 }).then(() => true, () => false);
  check("a file changed on disk since it was opened is not saved over", warned && (await readme()).includes("Changed by the agent."));
  await tools.shot("editor-conflict");
  await conflict.getByRole("button", { name: "Overwrite" }).click();
  let overwritten = false;
  for (let i = 0; i < 40 && !overwritten; i++) {
    overwritten = (await readme()).includes("Mine.");
    if (!overwritten) await new Promise((r) => setTimeout(r, 250));
  }
  check("Overwrite writes the editor's version", overwritten);
  await page.getByRole("button", { name: "Preview Markdown" }).click();
  const markdownPreview = page.locator('[data-part="markdown-preview"]');
  const previewText = await markdownPreview.innerText({ timeout: 10000 }).catch(() => "");
  check(
    "the editor previews a Markdown file as rendered text",
    previewText.includes("alpha service") && !previewText.includes("#") && !(await code.isVisible()),
  );
  await checkCodeSample(page, DESKTOP.width);
  await tools.shot("editor-markdown-preview");
  await page.getByRole("button", { name: "Preview Markdown" }).click();
  check("the preview button brings the text back", await code.isVisible());

  // A terminal: a real shell in the task's worktree.
  await page.goto(`${base}/tasks/${workId}/terminal`);
  const newTerminal = page.getByRole("button", { name: /New terminal/ });
  await newTerminal.waitFor({ timeout: 15000 });
  if ((await page.locator(".xterm").count()) === 0) await newTerminal.click();
  const prompted = await page
    .waitForFunction(() => document.querySelector(".xterm-rows")?.textContent.trim(), null, { timeout: 15000 })
    .then(() => true, () => false);
  check("a terminal opens with a prompt", prompted);
  const bottomGap = await page.getByRole("group", { name: "Terminal", exact: true }).evaluate((panel) => {
    const lastRow = panel.querySelector(".xterm-rows > :last-child");
    const bottom = panel.getBoundingClientRect().top + panel.clientTop + panel.clientHeight;
    return bottom - lastRow.getBoundingClientRect().bottom;
  });
  check("the last terminal row leaves at least 8px of bottom padding", bottomGap >= 8, `${bottomGap}px`);
  await page.locator(".xterm").first().click();
  await page.waitForTimeout(500);
  await page.keyboard.type("echo calin-$((6*7)) && pwd\n");
  const printed = await page
    .waitForFunction(() => document.querySelector(".xterm")?.textContent.includes("calin-42"), null, { timeout: 15000 })
    .then(() => true, () => false);
  check("the terminal runs a command", printed);
  check(
    "the shell starts in the task's worktree",
    await page.evaluate(() => /\.worktrees\//.test(document.querySelector(".xterm")?.textContent ?? "")),
  );
  await tools.shot("terminal");

  // ---- Artifacts: a page a shell command wrote into an ignored folder (what archify does) shows,
  // and runs in a sandbox that reaches neither the app's API nor its cookies.
  const graphDir = join(alphaWt.path, ".archify", "architecture-x-1");
  const testResults = join(alphaWt.path, "test-results");
  mkdirSync(testResults, { recursive: true });
  writeFileSync(join(testResults, "test-failure.png"), "test output");
  mkdirSync(graphDir, { recursive: true });
  writeFileSync(join(alphaWt.path, ".gitignore"), ".archify/\n");
  writeFileSync(join(graphDir, "analysis.md"), "# Analysis\n\nThe graph shows how the services connect.");
  writeFileSync(
    join(graphDir, "x.html"),
    `<html><body><h1 id="t">Graph</h1><script>
document.getElementById("t").textContent = "Graph ran";
fetch("/api/v1/sessions").then(() => document.body.append(" LEAK"), () => document.body.append(" blocked"));
try { document.body.append(" cookie:[" + document.cookie + "]"); } catch (e) { document.body.append(" cookie:denied"); }
</script></body></html>`,
  );
  const userFolder = join(env.scratch, "home", "sessions", workId, "work", "artifacts");
  mkdirSync(join(userFolder, "shots"), { recursive: true });
  writeFileSync(join(userFolder, "report.md"), "# Report\n\nThe notes are tidy.");
  writeFileSync(join(userFolder, "shots", "check.svg"), '<svg xmlns="http://www.w3.org/2000/svg" width="40" height="40"><rect width="40" height="40" fill="teal"/></svg>');
  const flowUrl = `${base}/tasks/${workId}`;
  await page.goto(agentChat);
  await openFlow(page);
  await page.waitForURL(flowUrl, { timeout: 15000 });
  const infoArtifact = page.getByRole("button", { name: /x\.html/ });
  const artifactDialog = page.getByRole("dialog", { name: "Artifact, full size" });
  const graph = page.frameLocator('[role="dialog"] iframe');
  for (const viewport of [DESKTOP, PHONE]) {
    await page.setViewportSize(viewport);
    await infoArtifact.click();
    await graph.getByText("Graph ran").waitFor({ timeout: 15000 });
    check(`Info opens the page over Flow at ${viewport.width}px`, page.url() === flowUrl && !(await overflows(page)), page.url());
    await artifactDialog.getByRole("button", { name: "Close", exact: true }).click();
    await artifactDialog.waitFor({ state: "hidden" });
    check(`closing the page keeps Info at ${viewport.width}px`, page.url() === flowUrl && await infoArtifact.isVisible(), page.url());
  }
  const infoArtifacts = page.getByRole("region", { name: "Artifacts", exact: true });
  check("Info lists only the files for the user",
    await infoArtifacts.getByText("report.md", { exact: true }).isVisible() &&
    await infoArtifacts.getByText("analysis.md", { exact: true }).count() === 0);
  await page.setViewportSize(DESKTOP);
  await page.goto(`${flowUrl}/artifacts`);
  await page.getByText("x.html", { exact: true }).first().waitFor({ timeout: 15000 });
  check("a page written into an ignored folder is an artifact", true);
  const artifactCards = page.locator("main");
  check("edited tracked files stay out of Artifacts", (await artifactCards.getByText("README.md", { exact: true }).count()) === 0);
  check("test output stays out of Artifacts", (await artifactCards.getByText("test-failure.png", { exact: true }).count()) === 0);
  const cardFrame = page.frameLocator('main [data-part="preview"] iframe').first();
  await cardFrame.getByText("Graph ran").waitFor({ timeout: 15000 });
  check("a page's card previews the page itself", true);
  const showArtifacts = async (viewport) => {
    await page.setViewportSize(viewport);
    await page.goto(`${flowUrl}/artifacts`);
    await artifactCards.getByRole("listitem", { name: "x.html" }).waitFor({ timeout: 15000 });
  };
  const otherFiles = artifactCards.getByRole("region", { name: "Other files" });
  const otherToggle = otherFiles.getByRole("button", { name: /^Other files/ });
  const openOther = async () => {
    if (await otherToggle.getAttribute("aria-expanded") === "false") await otherToggle.click();
  };
  check("the other files start folded, with no preview",
    await otherToggle.getAttribute("aria-expanded") === "false" &&
    await otherFiles.locator("li, iframe, img").count() === 0);
  for (const viewport of [DESKTOP, PHONE]) {
    await showArtifacts(viewport);
    await otherToggle.scrollIntoViewIfNeeded();
    await tools.shot(`artifact-cards-${viewport.width}`);
    const box = await otherToggle.boundingBox();
    check(`the folded section fits at ${viewport.width}px`,
      !(await overflows(page)) && (viewport !== PHONE || box.height >= 44), JSON.stringify(box));
  }
  await showArtifacts(DESKTOP);
  const searchArtifacts = artifactCards.getByRole("searchbox", { name: "Search artifacts" });
  const sortArtifacts = artifactCards.getByRole("combobox", { name: "Sort by" });
  const userNames = () => artifactCards.locator("li[aria-label]").evaluateAll((items) => items.map((item) => item.ariaLabel));
  check("the cards show only the files for the user", (await userNames()).sort().join() === "report.md,x.html", (await userNames()).join());
  await searchArtifacts.fill("analysis");
  await artifactCards.getByText("1 other file matches.").waitFor();
  check("a search that matches only other files says so", (await userNames()).length === 0);
  await searchArtifacts.clear();
  await openOther();
  const cards = otherFiles.locator("li[aria-label]");
  await cards.first().waitFor();
  const cardNames = () => cards.evaluateAll((items) => items.map((item) => item.ariaLabel));
  const newest = await cardNames();
  check("direct load puts the newer analysis ahead of the planner's notes",
    await sortArtifacts.inputValue() === "newest" && newest.indexOf("analysis.md") >= 0 &&
    newest.indexOf("analysis.md") < newest.indexOf("calin-mock-notes.md"));
  check("a subfolder of the artifacts folder holds other files", newest.includes("check.svg"), newest.join());
  for (const viewport of [DESKTOP, PHONE]) {
    await showArtifacts(viewport);
    await openOther();
    await searchArtifacts.fill(".MD");
    await sortArtifacts.selectOption({ label: "Name" });
    check(`search and Name order at ${viewport.width}px`,
      (await cardNames()).join() === "analysis.md,calin-mock-notes.md" && !(await overflows(page)));
    await tools.shot(`artifact-search-name-${viewport.width}`);
    await sortArtifacts.selectOption({ label: "Value" });
    await cards.first().getByText("calin-mock-notes.md", { exact: true }).waitFor({ timeout: 15000 });
    check(`Value puts the planner's file first at ${viewport.width}px`,
      (await cardNames()).join() === "calin-mock-notes.md,analysis.md");
    await tools.shot(`artifact-search-value-${viewport.width}`);
    await searchArtifacts.fill("missing-file");
    await artifactCards.getByText("No matching artifacts.").waitFor();
    await searchArtifacts.clear();
    await sortArtifacts.selectOption({ label: "Newest" });
    check(`clearing restores all cards in the original order at ${viewport.width}px`,
      (await cardNames()).join() === newest.join());
  }
  await showArtifacts(DESKTOP);
  const tabLink = (scope) => scope.getByRole("link", { name: "Open in new tab", exact: true });
  const cardLink = tabLink(page.getByRole("main"));
  const cardUrl = await cardLink.evaluate((link) => link.href);
  await cardLink.hover();
  await page.getByRole("tooltip").filter({ hasText: /^Open in new tab$/ }).waitFor();
  check("the HTML card offers an icon with an Open in new tab tooltip", (await cardLink.locator("svg").count()) === 1 && (await cardLink.innerText()) === "");
  await artifactCards.getByRole("listitem", { name: "x.html" }).getByRole("button", { name: "Open full size" }).click();
  await graph.getByText("Graph ran").waitFor({ timeout: 15000 });
  const framed = await graph.locator("body").innerText();
  check("the page's own script runs in its frame", framed.includes("Graph ran"));
  check("the page cannot call the app's API", framed.includes("blocked") && !framed.includes("LEAK"), framed);
  check("the page sees no cookie", !/cookie:\[[^\]]/.test(framed), framed);
  await tools.shot("artifact");
  const dialogLink = tabLink(page.getByRole("dialog"));
  const [artifactTab] = await Promise.all([page.waitForEvent("popup"), dialogLink.click()]);
  const tabFrame = artifactTab.frameLocator("main iframe");
  await tabFrame.getByText("Graph ran").waitFor({ timeout: 15000 });
  check("the dialog opens the card's Calin view and stays open", artifactTab.url() === cardUrl && await dialogLink.isVisible());
  const artifactHeader = await artifactTab.locator("header").innerText();
  check("the new tab identifies the artifact and has no opener or referrer",
    artifactHeader.includes("Calin") && artifactHeader.includes("x.html") &&
    await artifactTab.evaluate(() => window.opener === null && document.referrer === ""));
  const frameBox = await artifactTab.locator("main iframe").boundingBox();
  check("the sandbox fills the tab below the header",
    frameBox.x === 0 && frameBox.width === DESKTOP.width && frameBox.y + frameBox.height === DESKTOP.height,
    JSON.stringify(frameBox));
  await artifactTab.screenshot({ path: join(shots, "artifact-tab.png") });
  await artifactTab.setViewportSize(PHONE);
  await artifactTab.reload();
  await tabFrame.getByText("Graph ran").waitFor({ timeout: 15000 });
  const reloaded = await tabFrame.locator("body").innerText();
  check("the sandbox survives a reload at phone width", reloaded.includes("blocked") && reloaded.includes("cookie:denied") && !(await overflows(artifactTab)), reloaded);
  const rawPage = await artifactTab.locator("main iframe").getAttribute("src");
  const direct = await artifactTab.goto(new URL(rawPage, base).href);
  check("a direct visit to the HTML file is refused", direct?.status() === 403);
  await artifactTab.close();
  // The save refused on purpose answers 409.
  // The artifact page's refused request and its refused storage are the sandbox working: the frame reports both.
  const toolErrors = tools.errors.filter((e) => !/409|Content Security Policy|sandboxed and lacks the/.test(e));
  check("the tools console has no unexpected error", toolErrors.length === 0, JSON.stringify(toolErrors).slice(0, 300));

  // ---- The GitHub page in dry run: lists, a preview in the address, Start a task from an issue.
  const gh = await open(DESKTOP, "github");
  current = gh;
  page = gh.page;
  await page.goto(`${base}/github/pulls`);
  const pulls = page.getByRole("table", { name: "Pull requests" });
  await pulls.getByText("Sample pull request: bump the dependencies").first().waitFor({ timeout: 20000 });
  check("the GitHub page lists every repo's pull requests", (await pulls.innerText()).includes("Sample pull request"));
  // The made-up dark-theme pull request says "Closes #3": its Issue column links the sample issue.
  const darkTheme = pulls.getByRole("row").filter({ hasText: "add a dark theme" }).first();
  check("a pull request names the issue its description closes, as a link to the issue", (await darkTheme.getByRole("link", { name: "#3", exact: true }).count()) === 1 && /issues\?preview=/.test((await darkTheme.getByRole("link", { name: "#3", exact: true }).getAttribute("href")) ?? ""), await darkTheme.innerText());
  const diagramId = "01cf3d27-9718-45ff-85cf-589b296be013";
  const diagramUrl = `https://github.com/user-attachments/assets/${diagramId}`;
  const foldedId = "f1d9e806-df98-43ab-97aa-79dc8c30f74a";
  let foldedRequests = 0;
  await page.route(`${base}/api/v1/github/attachments/${foldedId}`, (route) => {
    foldedRequests++;
    return route.continue();
  });
  const pendingImage = Promise.withResolvers();
  const imagePath = `/api/v1/github/attachments/${diagramId}`;
  const diagramRequest = page.waitForRequest(`${base}${imagePath}`);
  await page.route(`${base}${imagePath}`, async (route) => {
    await pendingImage.promise;
    await route.fulfill({ path: "../docs/specs/diagrams/calin-architecture.svg", contentType: "image/svg+xml" });
  });
  const pullDetailPath = "**/api/v1/repos/*/pull-requests/*";
  await page.route(pullDetailPath, async (route) => {
    const response = await route.fetch();
    const body = [
      "## Architecture",
      "Changes to <code>calin-server</code>",
      "",
      `<a href="${diagramUrl}"><picture><source media="(prefers-color-scheme: dark)" srcset="${diagramUrl}"><img alt="Calin architecture" src="${diagramUrl}"></picture></a>`,
      "",
      "<details><summary><b>How it works</b></summary>",
      "",
      "The **server** runs the agents.",
      "",
      `![Server diagram](https://github.com/user-attachments/assets/${foldedId})`,
      "",
      "</details>",
    ].join("\n");
    await route.fulfill({ response, json: { ...await response.json(), body } });
  });
  await pulls.getByText("Sample pull request: bump the dependencies").first().click();
  await page.waitForURL(/[?&]preview=/, { timeout: 10000 });
  const preview = page.getByRole("complementary", { name: "Preview" });
  // The panel shows "Loading…" before the pull request arrives.
  await preview.getByText("bump the dependencies").first().waitFor({ timeout: 15000 });
  check("a pull request opens in a preview, in the address", (await preview.innerText()).includes("bump the dependencies"));
  const imageRequest = await diagramRequest;
  const folded = preview.getByText("The server runs the agents.");
  const collapsed = !(await folded.isVisible());
  check("a collapsed PR section has not requested its diagram", foldedRequests === 0);
  await preview.locator("summary").filter({ hasText: "How it works" }).click();
  check("the PR formats code and expands Markdown while its image is still pending",
    collapsed && await folded.isVisible() && await preview.locator("code").getByText("calin-server").isVisible());
  check("the image request uses the paired browser", Boolean(await imageRequest.headerValue("x-calin-browser-key")));
  pendingImage.resolve();
  const diagram = preview.getByRole("img", { name: "Calin architecture" });
  await diagram.waitFor({ timeout: 5000 });
  await diagram.evaluate((image) => image.decode());
  const serverImage = preview.getByRole("img", { name: "Server diagram" });
  await serverImage.waitFor({ timeout: 5000 });
  await serverImage.evaluate((image) => image.decode());
  check("expanding the section loads its diagram from Calin once", foldedRequests === 1);
  check("the PR diagram links to the original GitHub attachment",
    await diagram.evaluate((image) => image.closest("a")?.href) === diagramUrl);
  for (const viewport of [DESKTOP, PHONE]) {
    if (viewport === PHONE) {
      await page.setViewportSize(PHONE);
      await page.reload();
    }
    await diagram.waitFor({ timeout: 10000 });
    await diagram.evaluate((image) => image.decode());
    const box = await diagram.boundingBox();
    const panel = await preview.boundingBox();
    check(`the PR diagram fits the preview at ${viewport.width}px`,
      box.width > 0 && box.width < await diagram.evaluate((image) => image.naturalWidth) &&
      box.x >= panel.x && box.x + box.width <= panel.x + panel.width + 1 && !(await overflows(page)));
    await gh.shot(viewport === PHONE ? "preview-phone" : "preview");
  }
  await page.unroute(pullDetailPath);
  await page.setViewportSize(DESKTOP);
  await preview.getByRole("link", { name: "Open at full size" }).waitFor();
  await preview.getByRole("textbox", { name: "Add a comment" }).fill("Looks good from Calin's e2e");
  await preview.getByRole("button", { name: /^Comment/ }).click();
  await gh.bodyHas("Looks good from Calin's e2e", 10000);
  check("a comment posted from the preview shows on it", true);
  const previewUrl = page.url();
  await page.goBack();
  await page.waitForURL(`${base}/github/pulls`, { timeout: 10000 });
  check("Back closes the preview", (await page.getByRole("complementary", { name: "Preview" }).count()) === 0);
  await page.goForward();
  await page.waitForURL(previewUrl, { timeout: 10000 });
  await page.getByRole("complementary", { name: "Preview" }).waitFor({ timeout: 10000 });
  check("Forward opens it again", true);
  await page.goto(`${base}/github/issues`);
  const issues = page.getByRole("table", { name: "My issues" });
  await issues.waitFor({ timeout: 20000 });
  check("the issues table has a created and an updated column", (await issues.getByRole("columnheader", { name: "Created" }).count()) === 1 && (await issues.getByRole("columnheader", { name: "Updated" }).count()) === 1);
  const issueRows = async () => (await issues.getByRole("row").count()) - 1;
  const allIssues = await issueRows();
  // The row's first link is its New task icon: the issue's title is the first link to a preview.
  const firstIssue = () => issues.getByRole("row").nth(1).locator('a[href*="preview="]').first().innerText();
  const created = issues.getByRole("columnheader", { name: "Issue" });
  await created.getByRole("button").click();
  const ascending = await firstIssue();
  await created.getByRole("button").click();
  check("a click on a header sorts the issues, a second click reverses them", (await created.getAttribute("aria-sort")) === "descending" && (allIssues < 2 || (await firstIssue()) !== ascending), `${ascending} / ${await firstIssue()}`);
  await created.getByRole("button").click();
  check("the issues have no label and no sort buttons", (await page.getByRole("group", { name: "Label" }).count()) === 0 && (await page.getByRole("group", { name: "Sort" }).count()) === 0);
  await gh.shot("issues");
  await page.getByRole("group", { name: "Show" }).getByRole("button", { name: "Mine" }).click();
  check("Mine keeps the sample user's issues", (await issueRows()) === allIssues);
  await page.getByRole("group", { name: "Show" }).getByRole("button", { name: "All" }).click();
  // Every issue is read only now: Mine is one cheap search, All a read per repo.
  await issues.getByRole("row").nth(allIssues + 1).waitFor({ timeout: 20000 });
  check("All shows more issues than Mine, and the page has no problem line or limit note", (await issueRows()) > allIssues && (await page.locator('main [role="alert"]').count()) === 0 && (await page.getByText(/hourly limit/).count()) === 0);
  const linkedToDarkTheme = issues.getByRole("row").filter({ hasText: "#3" }).filter({ hasText: /#6\s*Draft/ });
  check("an issue lists the pull request that refers to it", (await linkedToDarkTheme.count()) >= 1 && !(await linkedToDarkTheme.first().innerText()).includes("No pull request"), await issues.innerText());
  const projectColumns = async () => (await issues.getByRole("columnheader", { name: /^(Status|Sprint|Priority)/ }).count());
  check("the issues table has no Status, Sprint or Priority column without a project", (await projectColumns()) === 0);
  check("no project, no note about hidden columns", (await page.getByText(/are hidden/).count()) === 0);
  const settings = (await api("GET", "/settings")).body;
  await api("PUT", "/settings", { ...settings, github_project: "acme/1" });
  await page.reload();
  await issues.waitFor({ timeout: 20000 });
  await issues.getByRole("columnheader", { name: /^Sprint/ }).waitFor({ timeout: 20000 });
  const projectHeads = (await issues.getByRole("columnheader").allInnerTexts()).map((text) => text.toLowerCase());
  check("with a project the issues table has Priority as its second column, then Status and Sprint after Task", (await projectColumns()) === 3 && projectHeads[1] === "priority" && projectHeads.slice(-3).join() === "task,status,sprint", projectHeads.join());
  const issueLines = await tableLines(page, "My issues");
  check("the issues table's header separators and body lines are on the same x, with the same height, and every cell has 12 px each side", issueLines.counts[0] === 10 && issueLines.counts[1] === 10 && Math.max(...issueLines.gaps) <= 0.5 && issueLines.heights.length === 1 && issueLines.heights[0] === issueLines.headerHeight && issueLines.pads.join() === "12px", JSON.stringify(issueLines));
  await gh.shot("issues-project-columns");
  const statusCell = (row) => issues.getByRole("row").nth(row).getByRole("cell").nth(9).innerText();
  const statusLast = (await issues.getByRole("row").count()) - 1;
  await issues.getByRole("columnheader", { name: /^Status/ }).getByRole("button").click();
  check("sorting by Status follows the board's order and puts the issues without one last", (await issues.getByRole("columnheader", { name: /^Status/ }).getAttribute("aria-sort")) === "ascending" && (await statusCell(1)) === "In progress" && (await statusCell(statusLast)) === "None", `${await statusCell(1)} / ${await statusCell(statusLast)}`);
  await issues.getByRole("columnheader", { name: /^Status/ }).getByRole("button").click();
  await issues.getByRole("columnheader", { name: /^Status/ }).getByRole("button").click();
  await issues.getByRole("columnheader", { name: /^Sprint/ }).getByRole("button").click();
  const sprintCell = (row) => issues.getByRole("row").nth(row).getByRole("cell").nth(10).innerText();
  const lastRow = (await issues.getByRole("row").count()) - 1;
  check("sorting by Sprint puts the issues without a sprint last", (await issues.getByRole("columnheader", { name: /^Sprint/ }).getAttribute("aria-sort")) === "ascending" && /^Sprint \d+$/.test(await sprintCell(1)) && (await sprintCell(lastRow)) === "None", `${await sprintCell(1)} / ${await sprintCell(lastRow)}`);
  // Two more clicks bring the first order back, and the project goes away again.
  await issues.getByRole("columnheader", { name: /^Sprint/ }).getByRole("button").click();
  await issues.getByRole("columnheader", { name: /^Sprint/ }).getByRole("button").click();
  await api("PUT", "/settings", { ...settings, github_project: null });
  await page.reload();
  await issues.waitFor({ timeout: 20000 });
  await issues.getByRole("link", { name: /Start a task/ }).first().click();
  await page.waitForURL(/\/new$/, { timeout: 10000 });
  const filled = await taskPrompt(page).inputValue();
  check("Start a task from an issue fills the new task with its link", /\/issues\/\d+/.test(filled), filled);

  // ---- Several issues in one task: two of one repo and one of another, each on its own row,
  // all of them on record. The sample issues' own URLs are not on github.com, so the links are
  // written by hand against two new repos whose remote says GitHub (a repo's remote is read when
  // it is registered).
  const onGithub = async (name) => {
    const made = await repo(name, { "README.md": `# ${name}\n` }, { under: "github-repos" });
    execFileSync("git", ["-C", made.path, "remote", "add", "origin", `https://github.com/acme/${name}.git`], { stdio: "ignore" });
    const registered = await api("POST", "/repos", { path: made.path });
    if (registered.status !== 201) throw new Error(`could not register ${name}: ${JSON.stringify(registered.body)}`);
    return registered.body;
  };
  const alphaGh = await onGithub("gh-alpha");
  const betaGh = await onGithub("gh-beta");
  const sampleOf = async (repo) => (await api("GET", `/repos/${repo.id}/issues?state=open`)).body;
  const [alphaOne, alphaTwo] = await sampleOf(alphaGh);
  const [betaOne] = await sampleOf(betaGh);
  const several = [
    `https://github.com/acme/gh-alpha/issues/${alphaOne.number}`,
    `https://github.com/acme/gh-beta/issues/${betaOne.number}`,
    `https://github.com/acme/gh-alpha/issues/${alphaTwo.number}`,
  ];
  await page.goto(`${base}/new`);
  const severalBox = taskPrompt(page);
  await severalBox.fill(`Fix these:\n${several.join("\n")}\nand ${several[0]} again`);
  const linkedRows = page.locator('ul[aria-label="Linked issues"] > li');
  await page.getByText(alphaTwo.title).first().waitFor({ timeout: 15000 });
  check("three issue links, one of them repeated, are three rows under a plural label", (await linkedRows.count()) === 3 && (await page.getByText("Linked issues", { exact: true }).count()) === 1, await page.locator("main").innerText());
  check("each row names its repo and number", (await linkedRows.nth(0).innerText()).includes("gh-alpha") && (await linkedRows.nth(1).innerText()).includes("gh-beta") && (await linkedRows.nth(2).innerText()).includes(`#${alphaTwo.number}`), await linkedRows.allInnerTexts().then((all) => all.join(" | ")));
  await gh.shot("new-task-issues");
  // The same page at 390 px (another browser would be one more pairing).
  await page.setViewportSize(PHONE);
  await page.goto(`${base}/new`);
  await severalBox.fill(`Fix these:\n${several.join("\n")}`);
  await linkedRows.nth(2).waitFor({ timeout: 15000 });
  check("on a phone the issue rows do not scroll the page sideways", await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), "scrolls sideways");
  await gh.shot("new-task-issues-phone");
  await page.setViewportSize(DESKTOP);
  await page.getByRole("button", { name: /^Start/ }).click();
  await page.waitForURL(/\/tasks\/[^/?]+/, { timeout: 15000 });
  const severalId = taskOf(page.url());
  await page.getByRole("tablist", { name: "Task details" }).getByRole("tab", { name: "Info" }).click();
  const severalPanel = page.locator('aside[aria-label="Task details"]');
  await severalPanel.getByText(betaOne.title).first().waitFor({ timeout: 15000 });
  const panelRows = await severalPanel.getByRole("link", { name: /#\d+$/ }).allInnerTexts();
  const issueNumbers = panelRows.map((row) => Number(/#(\d+)$/.exec(row.trim())?.[1])).filter((n) => [alphaOne.number, betaOne.number, alphaTwo.number].includes(n));
  check("the Info panel lists every issue the task started from, in order", issueNumbers.join() === [alphaOne.number, betaOne.number, alphaTwo.number].join(), JSON.stringify(panelRows));
  const severalLinks = (await api("GET", `/sessions/${severalId}`)).body.links.filter((link) => link.origin === "started_from");
  check("the task records all three issues as started from, in order", severalLinks.map((link) => `${link.repo_id}#${link.number}`).join() === [`${alphaGh.id}#${alphaOne.number}`, `${betaGh.id}#${betaOne.number}`, `${alphaGh.id}#${alphaTwo.number}`].join(), JSON.stringify(severalLinks));
  // ---- An agent creates a pull request and an issue with `gh` (GitHub work spec, section 1): the
  // task is linked to both as the call completes. The mock prints the address it is given, as
  // `gh` does; the dry run never runs `gh`.
  const madePull = await startTask("Open it. demo: gh https://github.com/acme/gh-alpha/pull/41", [alphaGh]);
  const madeIssue = await startTask("Report it. demo: gh https://github.com/acme/gh-alpha/issues/42", [alphaGh]);
  await settled(madePull, "review");
  await settled(madeIssue, "review");
  const madeLinks = async (id) => (await api("GET", `/sessions/${id}`)).body.links.filter((link) => link.origin === "opened");
  const pullLinks = await madeLinks(madePull);
  check("a pull request the agent created is linked to its task as opened, from the call", pullLinks.length === 1 && pullLinks[0].kind === "pull_request" && pullLinks[0].number === 41 && pullLinks[0].repo_id === alphaGh.id && pullLinks[0].title === "Created by the agent", JSON.stringify(pullLinks));
  const issueLinks = await madeLinks(madeIssue);
  check("an issue the agent created is linked to its task as opened, from the call", issueLinks.length === 1 && issueLinks[0].kind === "issue" && issueLinks[0].number === 42, JSON.stringify(issueLinks));
  await page.goto(`${base}/tasks/${madeIssue}`);
  await page.getByRole("tablist", { name: "Task details" }).getByRole("tab", { name: "Info" }).click();
  const madePanel = page.locator('aside[aria-label="Task details"]');
  await madePanel.getByText("created here").first().waitFor({ timeout: 15000 });
  check("the Info panel lists the issue the task created, labelled as created here", (await madePanel.innerText()).includes("#42"), await madePanel.innerText());
  await page.goto(`${base}/tasks/${madePull}`);
  await page.getByRole("tablist", { name: "Task details" }).getByRole("tab", { name: "Info" }).click();
  await madePanel.getByText("#41").first().waitFor({ timeout: 15000 });
  check("the Info panel lists the pull request the task created", (await madePanel.innerText()).includes("Created by the agent"), await madePanel.innerText());
  const unreadPull = await madePanel.locator('[data-pull="41"] a[href*="pull="]').innerText();
  check("an unread pull request does not claim to be open", unreadPull.includes("Not read yet") && !unreadPull.includes("Open"), unreadPull);
  for (const id of [madePull, madeIssue]) {
    await api("POST", `/sessions/${id}/stop`);
    await settled(id, "cancelled");
  }
  // Take the two repos back out, so the later pages see the repos they were written for.
  await api("POST", `/sessions/${severalId}/stop`);
  await settled(severalId, "cancelled");
  for (const gone of [alphaGh, betaGh]) await api("DELETE", `/repos/${gone.id}`);
  check("the GitHub console is clean", gh.errors.length === 0, JSON.stringify(gh.errors).slice(0, 300));

  // ---- Resizing: panels and table columns follow a drag, and keep their size after a reload.
  const sizing = await open(DESKTOP, "resize");
  current = sizing;
  page = sizing.page;
  // Drags a separator by `delta` px along its axis: x for a vertical one, y for a horizontal one.
  const drag = async (separator, delta, axis = "x") => {
    const box = await separator.boundingBox();
    const [x, y] = [box.x + box.width / 2, box.y + box.height / 2];
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.move(axis === "x" ? x + delta : x, axis === "x" ? y : y + delta, { steps: 5 });
    await page.mouse.up();
  };
  const widthOf = async (locator) => Math.round((await locator.boundingBox()).width);
  await page.goto(`${base}/github/issues`);
  const sizedIssues = page.getByRole("table", { name: "My issues" });
  await sizedIssues.waitFor({ timeout: 20000 });
  const work = page.getByRole("navigation", { name: "Work" });
  const leftBefore = await widthOf(work);
  await drag(page.getByRole("separator", { name: "Left panel" }), 60);
  const leftAfter = await widthOf(work);
  check("dragging the left panel's separator widens it", leftAfter > leftBefore + 40, `${leftBefore} -> ${leftAfter}`);
  // Each border sizes the column on its left. The wide Issue column too, from its width on
  // screen: the column after it (State) keeps its width and moves.
  const stateColumn = sizedIssues.getByRole("separator", { name: "Resize Issue and State" });
  const labelBorder = sizedIssues.getByRole("separator", { name: "Resize State and Label" });
  const headWidth = async (name) => widthOf(sizedIssues.getByRole("columnheader", { name }));
  // A table wider than its card (State made very wide) squeezes the wide Issue column, which
  // has no saved width yet: its border still sizes Issue, in the direction of the drag.
  await drag(labelBorder, 900);
  const [issueTight, stateWide] = [await headWidth("Issue"), await headWidth("State")];
  await drag(stateColumn, 50);
  check("in a table wider than its card, the border after the wide column sizes that column", Math.abs((await headWidth("Issue")) - (issueTight + 50)) <= 2 && Math.abs((await headWidth("State")) - stateWide) <= 1, `${issueTight}/${stateWide} -> ${await headWidth("Issue")}/${await headWidth("State")}`);
  await drag(stateColumn, -30);
  check("and a drag to the left makes it narrower", Math.abs((await headWidth("Issue")) - (issueTight + 20)) <= 2 && Math.abs((await headWidth("State")) - stateWide) <= 1, `${issueTight}/${stateWide} -> ${await headWidth("Issue")}/${await headWidth("State")}`);
  await sizing.shot("issues-columns-wide");
  for (const one of [stateColumn, labelBorder]) await one.dispatchEvent("dblclick");
  const [issueWas, stateFirst] = [await headWidth("Issue"), await headWidth("State")];
  await drag(stateColumn, -40);
  check("dragging the border after the wide column sizes that column, and the next one keeps its width", Math.abs((await headWidth("Issue")) - (issueWas - 40)) <= 2 && Math.abs((await headWidth("State")) - stateFirst) <= 1, `${issueWas}/${stateFirst} -> ${await headWidth("Issue")}/${await headWidth("State")}`);
  const sum = async () => (await headWidth("State")) + (await headWidth("Label"));
  const [stateWas, labelWas, totalWas, tableWas] = [await headWidth("State"), await headWidth("Label"), await sum(), await widthOf(sizedIssues)];
  await drag(labelBorder, 20);
  check("dragging the border on a column's right sizes that column alone: the next one keeps its width and moves", (await headWidth("State")) >= stateWas + 18 && Math.abs((await headWidth("Label")) - labelWas) <= 1 && (await sum()) >= totalWas + 18 && tableWas > 0, `${stateWas}/${labelWas} -> ${await headWidth("State")}/${await headWidth("Label")}`);
  check("a drag on a column border does not sort the table", (await sizedIssues.locator('[aria-sort="ascending"], [aria-sort="descending"]').count()) === 0);
  await drag(labelBorder, -400);
  check("a column shrinks from its right border down to the smallest width", (await headWidth("State")) === 32, `${await headWidth("State")}`);
  const stateKept = Number(await stateColumn.getAttribute("aria-valuenow"));
  await sizing.shot("issues-columns");
  await page.reload();
  await page.getByRole("table", { name: "My issues" }).waitFor({ timeout: 20000 });
  check("panel and column sizes survive a reload", Math.abs((await widthOf(page.getByRole("navigation", { name: "Work" }))) - leftAfter) <= 1 && Number(await page.getByRole("separator", { name: "Resize Issue and State" }).getAttribute("aria-valuenow")) === stateKept);
  // The separator has no width of its own, so click where it is rather than on it.
  const edge = await page.getByRole("separator", { name: "Left panel" }).boundingBox();
  await page.mouse.dblclick(edge.x, edge.y + edge.height / 2);
  check("a double click on a separator brings the default size back", Math.abs((await widthOf(page.getByRole("navigation", { name: "Work" }))) - leftBefore) <= 1);
  // A header's label is dragged to move its column; the order is saved, exported and reset.
  const headsOf = async (scope) => (await scope.getByRole("columnheader").allInnerTexts()).map((text) => text.replace(/[↑↓]/g, "").trim().toLowerCase());
  const issueRowCells = () => sizedIssues.getByRole("row").nth(1).getByRole("cell").allInnerTexts();
  const defaultHeads = await headsOf(sizedIssues);
  const cellsBefore = await issueRowCells();
  const updatedLabel = sizedIssues.getByRole("columnheader", { name: "Updated" }).getByRole("button");
  const updatedBox = await updatedLabel.boundingBox();
  const issueBox = await sizedIssues.getByRole("columnheader", { name: "Issue" }).boundingBox();
  const labelY = updatedBox.y + updatedBox.height / 2;
  await page.mouse.move(updatedBox.x + updatedBox.width / 2, labelY);
  await page.mouse.down();
  await page.mouse.move(issueBox.x + 4, labelY, { steps: 12 });
  check("while a column is dragged, an insertion bar marks where it will land", (await sizedIssues.locator("[data-drop-marker]").count()) === 1);
  await page.mouse.up();
  const movedHeads = [defaultHeads[0], "updated", ...defaultHeads.slice(1, 5), ...defaultHeads.slice(6)];
  const expectedCells = [cellsBefore[0], cellsBefore[5], ...cellsBefore.slice(1, 5), ...cellsBefore.slice(6)];
  const afterCells = await issueRowCells();
  check("dragging Updated in front of Issue moves it in the header and in the first row", (await headsOf(sizedIssues)).join() === movedHeads.join() && afterCells.join("|") === expectedCells.join("|"), `${(await headsOf(sizedIssues)).join()} / ${afterCells.join("|")}`);
  check("a drag does not sort the table", (await sizedIssues.locator('[aria-sort="ascending"], [aria-sort="descending"]').count()) === 0);
  const movedLines = await tableLines(page, "My issues");
  check("after a reorder the header separators and body lines are still on the same x", movedLines.counts[0] === 7 && movedLines.counts[1] === 7 && Math.max(...movedLines.gaps) <= 0.5, JSON.stringify(movedLines));
  await sizing.shot("issues-reordered");
  await page.reload();
  await sizedIssues.waitFor({ timeout: 20000 });
  check("the column order survives a reload", (await headsOf(sizedIssues)).join() === movedHeads.join());
  await sizedIssues.hover();
  const resetColumns = page.getByRole("button", { name: "Reset columns" });
  check("the reset control is enabled when the order differs", await resetColumns.isEnabled());
  await sizing.shot("issues-reset-columns");
  // The GitHub preview is a panel too: its left border sizes it, one saved width for issues and
  // pull requests; it opens at full size in a dialog, which a reload keeps.
  await page.goto(`${base}/github/pulls`);
  await page.getByRole("table", { name: "Pull requests" }).getByText("Sample pull request: bump the dependencies").first().click();
  const panelOf = () => page.locator("main").getByRole("complementary", { name: "Preview" });
  await panelOf().waitFor({ timeout: 15000 });
  const previewBorder = page.getByRole("separator", { name: "Preview panel" });
  const pullsWidth = () => widthOf(page.getByRole("table", { name: "Pull requests" }));
  const [panelWidthBefore, listWidthBefore] = [await widthOf(panelOf()), await pullsWidth()];
  await drag(previewBorder, -120);
  const panelWidthAfter = await widthOf(panelOf());
  check("dragging the preview panel's left border widens it", panelWidthAfter > panelWidthBefore + 100, `${panelWidthBefore} -> ${panelWidthAfter}`);
  check("the preview lies over the list: the list keeps its width whatever the panel's", (await pullsWidth()) === listWidthBefore && listWidthBefore + panelWidthAfter > (await widthOf(page.locator("main"))), `${listWidthBefore} -> ${await pullsWidth()}`);
  await sizing.shot("github-preview-wide");
  await page.reload();
  await panelOf().waitFor({ timeout: 15000 });
  check("the preview panel's width survives a reload", Math.abs((await widthOf(panelOf())) - panelWidthAfter) <= 1, `${panelWidthAfter} -> ${await widthOf(panelOf())}`);
  await panelOf().getByRole("link", { name: "Open at full size" }).click();
  const fullDialog = page.getByRole("dialog", { name: "Pull request" });
  // Its panel shows "Loading…" first: wait for the pull request, so the links it lacks are absent for real.
  await fullDialog.getByText("bump the dependencies").first().waitFor({ timeout: 10000 });
  check("Open at full size shows the same pull request in a dialog, with no way to the page the user is on", new URL(page.url()).searchParams.get("full") === "1" && (await fullDialog.innerText()).includes("bump the dependencies") && (await fullDialog.getByRole("link", { name: "Open in the GitHub page" }).count()) === 0 && (await fullDialog.getByRole("link", { name: "Open at full size" }).count()) === 0, page.url());
  await sizing.shot("github-preview-full");
  // The made-up Copilot review of this pull request: its text, one open thread, one folded resolved thread; asking Copilot again.
  const reviewsOf = (within) => within.getByRole("region", { name: "Reviews" });
  await reviewsOf(fullDialog).waitFor({ timeout: 10000 });
  const threadHeads = (within) => reviewsOf(within).locator("button[aria-expanded]").evaluateAll((all) => all.map((one) => [one.textContent, one.getAttribute("aria-expanded")]));
  const reviewsText = await reviewsOf(fullDialog).innerText();
  const desktopThreads = await threadHeads(fullDialog);
  check("the Reviews part shows the Copilot review and its open thread, and folds the resolved one", reviewsText.includes("Copilot") && reviewsText.includes("Commented") && reviewsText.includes("Pull request overview") && reviewsText.includes("This unwrap can panic") && !reviewsText.includes("The version is pinned") && desktopThreads.length === 2 && desktopThreads[0][1] === "true" && desktopThreads[1][0].includes("Cargo.toml:7") && desktopThreads[1][0].includes("Resolved") && desktopThreads[1][1] === "false", JSON.stringify({ reviewsText, desktopThreads }));
  await page.screenshot({ path: join(shots, "desk-pr-reviews.png") });
  await fullDialog.getByRole("button", { name: "Copilot review", exact: true }).click();
  await fullDialog.getByRole("button", { name: "Copilot reviewing…", exact: true }).waitFor({ timeout: 15000 });
  check("Copilot review turns into Copilot reviewing…, spinning and disabled, and Copilot is named in Asked", (await fullDialog.getByRole("button", { name: "Copilot reviewing…", exact: true }).isDisabled()) && (await fullDialog.locator("button svg.animate-spin").count()) === 1 && (await reviewsOf(fullDialog).innerText()).includes("Asked: sample-reviewer, Copilot"));
  // The header keeps its place: the title is still on screen after the body is scrolled to its end.
  // The sample body is short, so a tall block makes it scroll.
  const stuck = async (scroller, within) => {
    await scroller.evaluate((element) => {
      const tall = document.createElement("div");
      tall.style.height = "3000px";
      // A flex column would shrink it back to nothing.
      tall.style.flex = "none";
      tall.dataset.e2eTall = "";
      element.append(tall);
      element.scrollTop = element.scrollHeight;
    });
    const box = await within.getByText("Sample pull request: bump the dependencies").first().boundingBox();
    const scrolled = await scroller.evaluate((element) => element.scrollTop);
    return { visible: box !== null && box.y >= 0 && box.y < 200, scrolled };
  };
  const inDialog = await stuck(fullDialog.locator("div.min-h-0.flex-1.overflow-y-auto").first(), fullDialog);
  check("in the full size dialog the title stays in view after the body is scrolled to its end", inDialog.scrolled > 0 && inDialog.visible, JSON.stringify(inDialog));
  const headerIcons = await fullDialog.getByRole("link", { name: "Open on GitHub" }).count() + (await fullDialog.getByRole("button", { name: "Close", exact: true }).count());
  check("the dialog's header has the GitHub link and the cross", headerIcons === 2, String(headerIcons));
  await page.screenshot({ path: join(shots, "desk-pr-header.png") });
  await page.reload();
  await page.getByRole("dialog", { name: "Pull request" }).waitFor({ timeout: 15000 });
  check("a reload keeps the full size dialog", true);
  // The Files changed tab: the dry run's three made-up files, read only; the title and the tabs stay in view.
  const filesTab = fullDialog.getByRole("tab", { name: /^Files changed/ });
  await filesTab.click();
  await fullDialog.getByRole("button", { name: /src\/greeting\.rs/ }).waitFor({ timeout: 10000 });
  const sampleFiles = [["src/greeting.rs", "modified"], ["docs/notes.md", "added"], ["src/legacy.rs", "deleted"]];
  const fileHeads = await Promise.all(sampleFiles.map(([path]) => fullDialog.getByRole("button", { name: new RegExp(path.replace(".", "\\.")) }).innerText()));
  check("the Files changed tab shows the three sample files, each with its status", sampleFiles.every(([path, status], at) => fileHeads[at].includes(path) && fileHeads[at].includes(status)), JSON.stringify(fileHeads));
  check("the Files changed tab says how many files, and shows the diff as read-only text", /3/.test(await filesTab.innerText()) && (await fullDialog.getByText("Welcome to the sample repository").count()) === 1 && (await fullDialog.getByText("+ comment").count()) === 0);
  const colouredPiece = (within) => within.locator("span[class*='text-code-']:not([class*='text-code-default'])").first().waitFor({ timeout: 10000 }).then(() => true, () => false);
  check("the Files changed tab colours the code of its diff", await colouredPiece(fullDialog));
  await page.screenshot({ path: join(shots, "desk-pr-diff.png") });
  const diffStuck = await stuck(fullDialog.getByText("src/legacy.rs").first().locator("xpath=ancestor::div[contains(@class,'overflow-y-auto')][1]"), fullDialog);
  const tabBox = await filesTab.boundingBox();
  check("on the Files changed tab the title and the tabs stay in view after the body is scrolled", diffStuck.scrolled > 0 && diffStuck.visible && tabBox !== null && tabBox.y >= 0 && tabBox.y < 250, JSON.stringify({ diffStuck, tabBox }));
  await page.keyboard.press("Escape");
  await page.getByRole("dialog", { name: "Pull request" }).waitFor({ state: "detached", timeout: 10000 });
  check("Escape closes the dialog and leaves the preview panel open", new URL(page.url()).searchParams.get("full") === null && (await panelOf().count()) === 1, page.url());
  // The drawer's header keeps its place too, and the pull request's actions sit in it.
  const inDrawer = await stuck(panelOf(), panelOf());
  check("in the drawer the title stays in view after the body is scrolled to its end", inDrawer.scrolled > 0 && inDrawer.visible, JSON.stringify(inDrawer));
  const drawerHeader = panelOf().locator(".sticky").first();
  check("the drawer's header holds the actions and the icon buttons, in order", (await drawerHeader.getByRole("button", { name: /^(Mark ready|Merge)/ }).count()) >= 1 && (await drawerHeader.locator('a[aria-label], button[aria-label]').evaluateAll((all) => all.map((one) => one.getAttribute("aria-label")).slice(-3).join(","))) === "Open on GitHub,Open at full size,Close");
  // The same preview at 390 px: whole page, a short header (the actions lead the body), every target 44 px, no sideways scroll.
  await page.setViewportSize(PHONE);
  await page.reload();
  const headerPage = page.getByRole("complementary", { name: "Preview" });
  await headerPage.getByText("bump the dependencies").first().waitFor({ timeout: 15000 });
  const phoneHeader = headerPage.locator(".sticky").first();
  const smallTargets = await phoneHeader.locator("a, button").evaluateAll((all) => all.filter((one) => one.getBoundingClientRect().height < 43.5 || one.getBoundingClientRect().width < 43.5).map((one) => one.getAttribute("aria-label") ?? one.textContent));
  check("on a phone every target of the preview header is at least 44 px", smallTargets.length === 0, smallTargets.join(","));
  check("on a phone the preview does not scroll the page sideways", !(await overflows(page)));
  check("the preview's header shows the base and the head branch", /Base branch main\s*←\s*head branch \S+/.test(await phoneHeader.locator(".font-code.wrap-anywhere").textContent()));
  const phoneMerge = await headerPage.getByRole("button", { name: "Merge", exact: true }).boundingBox();
  // The tab bar (44 px) sits in the same sticky block: the header proper is its first row.
  const phoneHeaderBox = await phoneHeader.locator("> div").first().boundingBox();
  check("on a phone the header is short and Merge leads the body, a 44 px target", (await phoneHeader.getByRole("button", { name: "Merge", exact: true }).count()) === 0 && phoneHeaderBox.height <= 140 && phoneMerge.height >= 43.5, JSON.stringify({ phoneHeaderBox, phoneMerge }));
  await page.screenshot({ path: join(shots, "phone-pr-header.png") });
  // The Reviews part at 390 px: the open thread unfolded, a long path wrapped, the resolved one folded, Copilot already asked above.
  await reviewsOf(headerPage).waitFor({ timeout: 10000 });
  await reviewsOf(headerPage).scrollIntoViewIfNeeded();
  const phoneThreads = await threadHeads(headerPage);
  const phoneCopilot = await headerPage.getByRole("button", { name: "Copilot reviewing…", exact: true }).boundingBox();
  check("on a phone the Reviews part shows the open thread and folds the resolved one, with no sideways scroll and 44 px targets", phoneThreads.length === 2 && phoneThreads[0][1] === "true" && phoneThreads[1][1] === "false" && !(await overflows(page)) && phoneCopilot !== null && phoneCopilot.height >= 43.5 && (await reviewsOf(headerPage).locator("button[aria-expanded]").evaluateAll((all) => all.every((one) => one.getBoundingClientRect().height >= 43.5))), JSON.stringify({ phoneThreads, phoneCopilot }));
  await page.screenshot({ path: join(shots, "phone-pr-reviews.png") });
  // The same pull request's files at 390 px: 44 px tabs, long lines kept inside the file's box, no sideways scroll.
  const phoneTabs = headerPage.getByRole("tab");
  const smallTabs = await phoneTabs.evaluateAll((all) => all.filter((one) => one.getBoundingClientRect().height < 43.5).map((one) => one.textContent));
  check("on a phone the preview's tabs are 44 px targets", (await phoneTabs.count()) === 2 && smallTabs.length === 0, smallTabs.join(","));
  await phoneTabs.nth(1).click();
  await headerPage.getByRole("button", { name: /src\/greeting\.rs/ }).waitFor({ timeout: 10000 });
  check("on a phone the Files changed tab does not scroll the page sideways, and shows the long line", !(await overflows(page)) && (await headerPage.getByText("Welcome to the sample repository").count()) === 1);
  check("on a phone the Files changed tab colours the code of its diff", await colouredPiece(headerPage));
  await page.screenshot({ path: join(shots, "phone-pr-diff.png") });
  await page.setViewportSize(DESKTOP);
  // The message box of a task: a handle on its top edge sets the height of the text field, kept in the browser.
  const sized = await startTask("Tidy the readme");
  await settled(sized, "review");
  await page.goto(`${base}/tasks/${sized}`);
  await leadChat(page);
  const field = page.getByRole("combobox", { name: /^Message / });
  await field.waitFor({ timeout: 15000 });
  const heightOf = async () => Math.round((await field.boundingBox()).height);
  const fieldBefore = await heightOf();
  const handle = page.getByRole("separator", { name: "Message box height" });
  await drag(handle, -160, "y");
  const fieldAfter = await heightOf();
  check("dragging the message box's top handle up makes the text field taller", fieldAfter >= fieldBefore + 150, `${fieldBefore} -> ${fieldAfter}`);
  await sizing.shot("message-box-tall");
  await page.reload();
  await field.waitFor({ timeout: 15000 });
  check("the message box's height survives a reload", Math.abs((await heightOf()) - fieldAfter) <= 1, `${fieldAfter} -> ${await heightOf()}`);
  const handleBox = await handle.boundingBox();
  await page.mouse.dblclick(handleBox.x + handleBox.width / 2, handleBox.y);
  check("a double click on the handle brings the default height back", Math.abs((await heightOf()) - fieldBefore) <= 1, `${await heightOf()}`);
  check("the resizing console is clean", sizing.errors.length === 0, JSON.stringify(sizing.errors).slice(0, 300));

  // ---- Export and import: the layout and the settings leave one browser as a file and arrive in another.
  const originalSettings = (await api("GET", "/settings")).body;
  await api("PUT", "/settings", { ...originalSettings, max_parallel: 3 });
  await page.goto(`${base}/settings/export`);
  await page.getByRole("button", { name: "Export the configuration" }).waitFor({ timeout: 20000 });
  const [download] = await Promise.all([page.waitForEvent("download"), page.getByRole("button", { name: "Export the configuration" }).click()]);
  const exportPath = await download.path();
  check("the export downloads calin-config-<date>.json", /^calin-config-\d{4}-\d{2}-\d{2}\.json$/.test(download.suggestedFilename()), download.suggestedFilename());
  await sizing.shot("export");
  const exportedText = readFileSync(exportPath, "utf8");
  const exportedFile = JSON.parse(exportedText);
  check("the file holds the dragged column width and the server's settings, and no working state", exportedFile.calin_config === 1 && exportedFile.interface.columns.issues !== undefined && exportedFile.interface.columnOrder.issues[1] === "Updated" && exportedFile.server.max_parallel === 3 && !/openTasks|drafts|places|token|secret/i.test(exportedText));
  await api("PUT", "/settings", { ...originalSettings, max_parallel: 5 });
  // The server pairs at most 16 browsers and this run is near that, so the same browser takes the
  // file after forgetting its layout, as a new one would.
  const importing = sizing;
  await page.evaluate(() => localStorage.removeItem("calin.app.ui.v1"));
  await importing.page.goto(`${base}/settings/export`);
  await importing.page.getByLabel("Configuration file").setInputFiles(exportPath);
  await importing.bodyHas("Nothing changes until you apply", 15000);
  const importText = await importing.page.locator("main").innerText();
  check("the preview lists the setting that differs, old to new", importText.includes("Tasks at once") && /5\s*→\s*3/.test(importText), importText.slice(0, 300));
  await importing.shot("import-preview");
  await importing.page.getByRole("button", { name: "Apply" }).click();
  await importing.bodyHas("settings are saved", 15000);
  check("applying saves the file's setting on the server", (await api("GET", "/settings")).body.max_parallel === 3);
  await importing.page.goto(`${base}/github/issues`);
  await importing.page.getByRole("table", { name: "My issues" }).waitFor({ timeout: 20000 });
  check("the other browser has the dragged column width, with no reload", Number(await importing.page.getByRole("separator", { name: "Resize Issue and State" }).getAttribute("aria-valuenow")) === stateKept);
  check("the other browser has the column order too", (await headsOf(importing.page.getByRole("table", { name: "My issues" }))).join() === movedHeads.join());
  await importing.page.getByRole("table", { name: "My issues" }).hover();
  await importing.page.getByRole("button", { name: "Reset columns" }).click();
  check("Reset columns brings the default order and widths back", (await headsOf(importing.page.getByRole("table", { name: "My issues" }))).join() === defaultHeads.join() && Number(await importing.page.getByRole("separator", { name: "Resize State and Label" }).getAttribute("aria-valuenow")) === stateFirst && (await importing.page.locator('button[aria-label="Reset columns"]').isDisabled()));
  await importing.page.goto(`${base}/settings/export`);
  await importing.page.getByLabel("Configuration file").setInputFiles({ name: "x.json", mimeType: "application/json", buffer: Buffer.from("{nope") });
  await importing.bodyHas("not valid JSON", 15000);
  check("a broken file is refused and says nothing changed", (await importing.page.locator("main").innerText()).includes("Nothing was changed."));
  await api("PUT", "/settings", originalSettings);
  // The same browser at a phone's width: the server allows only so many paired browsers.
  await importing.page.setViewportSize(PHONE);
  await importing.page.goto(`${base}/settings/export`);
  await importing.page.getByLabel("Configuration file").setInputFiles(exportPath);
  await importing.bodyHas("Nothing changes until you apply", 15000);
  check("export and import do not scroll sideways on a phone", !(await overflows(importing.page)));
  await importing.shot("import-preview-phone");
  check("the export and import console is clean", importing.errors.length === 0, JSON.stringify(importing.errors).slice(0, 300));
  await importing.page.setViewportSize(DESKTOP);
  current = sizing;

  // ---- Usage: filters add up, the grouping is a choice of its own, a task unfolds to its roles.
  // A coder task on the second model gives the page a second role, repo and model to tell apart.
  const coderTask = await api("POST", "/sessions", {
    prompt: "Review the beta page",
    permission_mode: "autonomous",
    role: "coder",
    model: mock.models[1].id,
    repos: [{ repo_id: beta.id }],
  });
  if (coderTask.status !== 201) throw new Error(`could not start the coder task: ${JSON.stringify(coderTask.body)}`);
  await settled(coderTask.body.session.id, "review");
  const spend = await open(DESKTOP, "usage-desk");
  current = spend;
  page = spend.page;
  await page.goto(`${base}/settings/usage?period=30`);
  const chart = page.locator("svg[data-chart]");
  await chart.waitFor({ timeout: 20000 });
  check("Usage explains the basis of Codex estimates", await page.getByText(/Codex estimates use OpenAI API rates from models.dev/).isVisible());
  const usageRows = () => page.getByRole("table", { name: "Usage" }).getByRole("row");
  const pressed = async (group, name) => (await page.getByRole("group", { name: group }).getByRole("button", { name, exact: true }).getAttribute("aria-pressed")) === "true";
  check("the usage chart has a text alternative and a bar for each of the 30 days", /^Cost per day/.test((await chart.getAttribute("aria-label")) ?? "") && (await page.locator("[data-bar]").count()) >= 30);
  check("the three figures are there", (await page.locator("section[aria-label=Today], section[aria-label='This period'], section[aria-label=Change]").count()) === 3);
  await spend.shot("overview");
  // Chips are filters that add up; the grouping is the segmented control, and neither changes the other.
  const repoChips = page.getByRole("group", { name: "Repo" });
  await repoChips.getByRole("button", { name: "beta-web", exact: true }).click();
  await page.waitForURL(/repo=/, { timeout: 10000 });
  check("a chip that is on says so", await pressed("Repo", "beta-web"));
  await page.getByRole("group", { name: "Group by" }).getByRole("button", { name: "Role", exact: true }).click();
  await page.waitForURL(/by=role/, { timeout: 10000 });
  check("the grouping kept the filter and the filter kept the grouping", new URL(page.url()).search.includes("repo=") && (await pressed("Group by", "Role")) && (await pressed("Repo", "beta-web")));
  await page.getByRole("group", { name: "Role" }).getByRole("button", { name: "coder", exact: true }).click();
  await page.waitForFunction(() => document.querySelectorAll("[role=table][aria-label=Usage] [role=row]").length === 2, null, { timeout: 10000 });
  check("beta-web and coder together leave one role in the table", (await usageRows().count()) === 2 && (await usageRows().nth(1).innerText()).includes("coder"));
  await page.getByRole("button", { name: "Clear filters" }).click();
  await page.waitForFunction(() => !location.search.includes("repo=") && !location.search.includes("role="), null, { timeout: 10000 });
  check("Clear filters takes every chip off and keeps the grouping", (await pressed("Group by", "Role")) && !(await pressed("Repo", "beta-web")));
  await page.getByRole("group", { name: "Measure" }).getByRole("button", { name: "Tokens", exact: true }).click();
  check("the measure switch redraws the chart in tokens", /^Tokens per day/.test((await chart.getAttribute("aria-label")) ?? ""));
  await page.getByRole("group", { name: "Group by" }).getByRole("button", { name: "Task", exact: true }).click();
  await page.waitForURL(/by=task/, { timeout: 10000 });
  const unfold = page.getByRole("button", { name: /^Roles of / }).first();
  await unfold.waitFor({ timeout: 10000 });
  await unfold.click();
  const roleRow = page.getByRole("list", { name: "Roles" }).getByRole("button").first();
  await roleRow.waitFor({ timeout: 10000 });
  await roleRow.click();
  check("a task unfolds to its roles and a role to its agents", (await unfold.getAttribute("aria-expanded")) === "true" && (await page.getByRole("list", { name: /^Agents of / }).first().isVisible()));
  await spend.shot("by-task");
  await page.getByRole("group", { name: "Period" }).getByRole("button", { name: "All", exact: true }).click();
  await page.waitForFunction(() => !document.querySelector("section[aria-label=Change]"), null, { timeout: 10000 });
  check("All hides the change against the previous period", !(await page.locator("section[aria-label=Change]").count()));
  check("the usage console is clean", spend.errors.length === 0, JSON.stringify(spend.errors).slice(0, 300));
  const spendPhone = await open(PHONE, "usage-phone");
  current = spendPhone;
  await spendPhone.page.goto(`${base}/settings/usage?by=repo`);
  await spendPhone.page.locator("svg[data-chart]").waitFor({ timeout: 20000 });
  check("the usage page does not scroll sideways on a phone", !(await overflows(spendPhone.page)));
  await spendPhone.shot("overview");
  await spendPhone.page.getByRole("group", { name: "Repo" }).scrollIntoViewIfNeeded();
  await spendPhone.shot("filters");
  await spendPhone.page.getByRole("table", { name: "Usage" }).scrollIntoViewIfNeeded();
  await spendPhone.shot("table");

  const phoneUsage = spendPhone.page;
  await phoneUsage.goto(`${base}/settings/usage?by=task&role=coder&repo=${beta.id}`);
  const comparison = phoneUsage.getByRole("region", { name: "Task comparison" });
  await comparison.scrollIntoViewIfNeeded();
  check("the filtered task median uses reported input and output", (await comparison.innerText()).includes("1,550") && (await comparison.innerText()).includes("Previous"));
  await comparison.locator("summary").click();
  check("the runner's cache readings reach the comparison", (await comparison.getByRole("row", { name: /Cache reads 800/ }).isVisible()) && (await comparison.getByRole("row", { name: /Cache writes 100/ }).isVisible()));
  await spendPhone.shot("comparison");
  await phoneUsage.getByRole("button", { name: /^Roles of / }).first().click();
  const taskTable = phoneUsage.getByRole("table", { name: "Usage", exact: true });
  await taskTable.locator("summary").click();
  check("the task reports uncached input and outcomes without horizontal scrolling", (await taskTable.getByRole("row", { name: "Uncached input 300", exact: true }).isVisible()) && (await taskTable.getByRole("row", { name: "Failed sessions 0", exact: true }).isVisible()) && !(await overflows(phoneUsage)));
  await spendPhone.shot("task-details");
  const savedOutputs = taskTable.getByRole("table", { name: "Saved outputs" });
  await savedOutputs.scrollIntoViewIfNeeded();
  check("missing saved output measurements stay unknown", (await savedOutputs.getByRole("row", { name: "Original bytes —", exact: true }).isVisible()) && (await savedOutputs.getByRole("row", { name: "Retrievals —", exact: true }).isVisible()));
  const compactions = taskTable.getByRole("table", { name: "Compactions" });
  await compactions.scrollIntoViewIfNeeded();
  check("compactions separate planner requests, provider activity and failures", (await compactions.getByRole("row", { name: "Requested 0", exact: true }).isVisible()) && (await compactions.getByRole("row", { name: "Provider-initiated 0", exact: true }).isVisible()) && (await compactions.getByRole("row", { name: "Failed compactions 0", exact: true }).isVisible()));
  await spendPhone.shot("compactions");
  await phoneUsage.route("**/usage?*by=session*", async (route) => {
    const response = await route.fetch();
    const report = await response.json();
    const current = report.analytics.current;
    current.counter_resets = 1;
    Object.assign(current, { tool_bytes_before: 8400, tool_bytes_after: 320, retrievals: 1 });
    delete current.cost_usd;
    delete current.median_cost_usd;
    await route.fulfill({ response, json: report });
  });
  await phoneUsage.reload();
  await phoneUsage.getByText("A counter reset makes the total cost uncertain.").waitFor();
  check("a counter reset switches the chart to tokens and explains why", /^Tokens per day/.test(await phoneUsage.locator("svg[data-chart]").getAttribute("aria-label")));
  await comparison.locator("summary").click();
  const measuredOutputs = comparison.getByRole("table", { name: "Saved outputs" });
  await measuredOutputs.scrollIntoViewIfNeeded();
  check("saved outputs show paired byte totals and observed retrievals", (await measuredOutputs.getByRole("row", { name: /Original bytes 8,400/ }).isVisible()) && (await measuredOutputs.getByRole("row", { name: /Delivered bytes 320/ }).isVisible()) && (await measuredOutputs.getByRole("row", { name: /Retrievals 1/ }).isVisible()) && !(await overflows(phoneUsage)));
  await spendPhone.shot("saved-outputs");

  // ---- A table sorts by a header (arrow and aria-sort follow, a third click restores the order); a phone sorts from "Sort by".
  const sorting = await open(DESKTOP, "tables-desk");
  current = sorting;
  await sorting.page.goto(`${base}/settings/shortcuts`);
  const shortcuts = sorting.page.getByRole("table", { name: "Shortcuts" });
  await shortcuts.waitFor({ timeout: 20000 });
  const firstCells = (page) => page.evaluate(() => [...document.querySelectorAll("[role=table][aria-label=Shortcuts] [role=row]")].slice(1).map((row) => row.querySelector("[role=cell]").textContent));
  const actionHead = shortcuts.getByRole("columnheader", { name: /^Action/ });
  const given = await firstCells(sorting.page);
  await actionHead.getByRole("button").click();
  const up = await firstCells(sorting.page);
  const upArrow = (await actionHead.innerText()).includes("↑");
  await sorting.shot("shortcuts-ascending");
  const shortcutLines = await tableLines(sorting.page, "Shortcuts");
  check("a settings table's header separators and body lines are on the same x, with the same height", shortcutLines.counts[0] > 0 && shortcutLines.counts[0] === shortcutLines.counts[1] && Math.max(...shortcutLines.gaps) <= 0.5 && shortcutLines.heights.length === 1 && shortcutLines.heights[0] === shortcutLines.headerHeight && shortcutLines.pads.join() === "12px", JSON.stringify(shortcutLines));
  // Every second row has the stripe colour; the others and the card have not.
  const rowColours = await sorting.page.evaluate(() => [...document.querySelectorAll("[role=table][aria-label=Shortcuts] [role=rowgroup] > *")].slice(0, 4).map((row) => getComputedStyle(row).backgroundColor));
  const stripe = await sorting.page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue("--c-stripe").trim());
  check("every second row of a table has the stripe colour", rowColours.length === 4 && rowColours[0] === rowColours[2] && rowColours[1] === rowColours[3] && rowColours[0] !== rowColours[1] && stripe !== "", rowColours.join(" | "));
  check("a table has a line between every two columns in its header and in each row", (await shortcuts.getByRole("separator").count()) === (await shortcuts.getByRole("columnheader").count()) - 1);
  await actionHead.getByRole("button").click();
  const down = await firstCells(sorting.page);
  await actionHead.getByRole("button").click();
  check("a header sorts a settings table: ascending with an arrow, descending reversed, a third click restores the order", given.length >= 2 && upArrow && JSON.stringify(up) !== JSON.stringify(given) && JSON.stringify(down) === JSON.stringify([...up].reverse()) && JSON.stringify(await firstCells(sorting.page)) === JSON.stringify(given) && (await actionHead.getAttribute("aria-sort")) === "none", `${given[0]} / ${up[0]} / ${down[0]}`);
  const newTaskRow = shortcuts.getByRole("row", { name: /New task/ });
  const newTaskKeys = newTaskRow.getByRole("button", { name: /keys of New task/ });
  const newTaskLink = sorting.page.getByRole("link", { name: "New task", exact: true });
  await newTaskKeys.click();
  await sorting.page.keyboard.press("Control+KeyK");
  const refusedKeys = await newTaskRow.getByRole("alert").innerText();
  check("keys another shortcut has are refused by name, and do not run it", refusedKeys.includes("already used by Search") && sorting.page.url().endsWith("/settings/shortcuts"), refusedKeys);
  await sorting.page.keyboard.press("Control+Shift+KeyU");
  await newTaskRow.getByRole("button", { name: "Reset" }).waitFor({ timeout: 10000 });
  check("a recorded shortcut shows on its row and on the New task button", (await newTaskKeys.innerText()) === "CTRL SHIFT U" && (await newTaskLink.getAttribute("aria-keyshortcuts")) === "Control+Shift+U");
  await sorting.shot("shortcuts-changed");
  await newTaskKeys.click();
  await sorting.page.keyboard.down("Control");
  await sorting.page.keyboard.down("KeyP");
  await sorting.page.keyboard.down("KeyP");
  await sorting.page.keyboard.up("KeyP");
  await sorting.page.keyboard.up("Control");
  check("keys still held after they are recorded do not run the shortcut", (await newTaskKeys.innerText()) === "CTRL P" && sorting.page.url().endsWith("/settings/shortcuts"));
  await newTaskKeys.click();
  await sorting.page.keyboard.press("Control+Shift+KeyU");
  await sorting.page.keyboard.press("Control+KeyJ");
  const oldKeysDead = sorting.page.url().endsWith("/settings/shortcuts");
  await sorting.page.keyboard.press("Control+Shift+KeyU");
  await sorting.page.waitForURL(`${base}/new`, { timeout: 10000 });
  check("the new keys open New task and the old ones no longer do", oldKeysDead);
  await sorting.page.goto(`${base}/settings/shortcuts`);
  await newTaskRow.getByRole("button", { name: "Reset" }).waitFor({ timeout: 20000 });
  check("a changed shortcut is still there after a reload", (await newTaskKeys.innerText()) === "CTRL SHIFT U");
  await newTaskRow.getByRole("button", { name: "Reset" }).click();
  await sorting.page.keyboard.press("Control+KeyJ");
  await sorting.page.waitForURL(`${base}/new`, { timeout: 10000 });
  check("Reset brings the default keys back", true);
  const sortingPhone = await open(PHONE, "tables-phone");
  current = sortingPhone;
  await sortingPhone.page.goto(`${base}/settings/shortcuts`);
  const sortBy = sortingPhone.page.getByRole("combobox", { name: "Sort by" });
  await sortBy.waitFor({ timeout: 20000 });
  const phoneGiven = await firstCells(sortingPhone.page);
  await sortBy.selectOption({ label: "Action" });
  const phoneUp = await firstCells(sortingPhone.page);
  await sortingPhone.page.getByRole("button", { name: /^Direction/ }).click();
  const phoneDown = await firstCells(sortingPhone.page);
  await sortingPhone.shot("sort-by");
  check("on a phone, Sort by and its direction button order the cards, with no sideways scroll", JSON.stringify(phoneUp) !== JSON.stringify(phoneGiven) && JSON.stringify(phoneDown) === JSON.stringify([...phoneUp].reverse()) && !(await overflows(sortingPhone.page)));
  const phoneShortcut = sortingPhone.page.getByRole("row", { name: /New task/ });
  const phoneKeys = phoneShortcut.getByRole("button", { name: /keys of New task/ });
  await phoneKeys.click();
  await sortingPhone.page.keyboard.press("Control+Shift+KeyU");
  const phoneReset = phoneShortcut.getByRole("button", { name: "Reset" });
  await phoneReset.waitFor({ timeout: 10000 });
  const keyTargets = await Promise.all([phoneKeys.boundingBox(), phoneReset.boundingBox()]);
  check("on a phone the keys and Reset are 44 px targets, with no sideways scroll", keyTargets.every((one) => one.height >= 44 && one.width >= 44) && !(await overflows(sortingPhone.page)), JSON.stringify(keyTargets));
  await sortingPhone.shot("shortcuts-changed");
  check("the sorting pages are clean", sorting.errors.length === 0 && sortingPhone.errors.length === 0, JSON.stringify([...sorting.errors, ...sortingPhone.errors]).slice(0, 300));

  // ---- Every page fills the window at a phone, laptop and wide width, with no sideways scroll.
  for (const width of [390, 1280, 1920]) {
    const wideWindow = await open({ width, height: 900 }, `tp-resizable-layout-${width}`);
    current = wideWindow;
    page = wideWindow.page;
    for (const [name, path] of [
      ["new-task", "/new"],
      ["github", "/github/issues"],
      ["pulls", "/github/pulls"],
      ["archived", "/archived"],
      ["settings-projects", "/settings/projects"],
      ["settings-usage", "/settings/usage"],
      ["settings-behaviour", "/settings/behaviour"],
      ["setup", "/setup"],
    ]) {
      await page.goto(`${base}${path}`);
      await page.locator("main, [role=table]").first().waitFor();
      await page.waitForTimeout(800);
      check(`${path} does not scroll sideways at ${width} px`, !(await overflows(page)));
      if (width >= 1280) {
        // At default widths no table scrolls inside its card: that is for tables the user widened.
        const scrolling = await page.locator("[role=table]").evaluateAll((tables) => tables.filter((t) => t.scrollWidth > t.clientWidth + 1).map((t) => `${t.getAttribute("aria-label")} ${t.scrollWidth} > ${t.clientWidth}`));
        check(`${path} has no table scrolling inside its card at ${width} px`, scrolling.length === 0, JSON.stringify(scrolling));
      }
      if (width >= 1024 && !path.startsWith("/github")) {
        // A page fills the centre: its content box is as wide as the area less its padding.
        const [main, content] = await Promise.all([
          page.locator("main").evaluate((el) => el.clientWidth),
          page.locator("main > div").first().evaluate((el) => el.clientWidth),
        ]);
        check(`${path} fills the window at ${width} px`, content >= main - 1, `${content} of ${main}`);
      }
      await wideWindow.shot(name);
    }
    check(`the console is clean at ${width} px`, wideWindow.errors.length === 0, JSON.stringify(wideWindow.errors).slice(0, 300));
  }

  // ---- A task's pull request: opened at full size over the task; the preview marks it ready and
  // merges it. Nothing merges without a click. A task has no tool of its own for pull requests.
  const linkPull = async (session, number) => {
    const linked = await api("POST", `/sessions/${session}/links`, { repo_id: alpha.id, kind: "pull_request", number });
    check(`pull request #${number} is linked to its task`, linked.status === 201, String(linked.status));
    return (await api("GET", `/sessions/${session}/pull-requests`)).body?.[0];
  };
  const notesId = await startTask("Write the release notes", [alpha]);
  await settled(notesId, "review");
  const notesPull = await linkPull(notesId, 5);
  page = (current = await open(DESKTOP, "pull-requests")).page;
  const prView = current;
  await page.goto(`${base}/tasks/${notesId}`);
  // The Info panel opens the task's pull request at full size over the task, not on the GitHub page.
  const taskPath = new URL(page.url()).pathname;
  const taskPull = page.getByRole("complementary", { name: "Task details" }).locator("[data-pull] a").first();
  await taskPull.waitFor({ timeout: 15000 });
  await taskPull.click();
  const workDialog = page.getByRole("dialog", { name: "Pull request" });
  await workDialog.waitFor({ timeout: 10000 });
  await workDialog.getByRole("link", { name: "Open in the GitHub page" }).waitFor({ timeout: 10000 });
  check("a task's pull request opens at full size over the task, with the task's address kept", new URL(page.url()).pathname === taskPath && new URL(page.url()).searchParams.get("pull") !== null && (await workDialog.getByRole("link", { name: "Open in the GitHub page" }).count()) === 1, page.url());
  await prView.shot("pull-over-task");
  await workDialog.getByRole("button", { name: "Close", exact: true }).click();
  await workDialog.waitFor({ state: "detached", timeout: 10000 });
  check("closing it goes back to the task as it was", new URL(page.url()).pathname === taskPath && new URL(page.url()).searchParams.get("pull") === null, page.url());
  // A script on this machine, even one that types the app's origin, gets no confirmation.
  const forged = { origin: base, "content-type": "application/json" };
  const askedByScript = await fetch(`${base}/api/v1/confirmations`, {
    method: "POST",
    headers: forged,
    body: JSON.stringify({ action: "merge", repo_id: alpha.id, number: notesPull?.number ?? 1, method: "squash", head_sha: "0".repeat(40) }),
  });
  check("a script with a forged origin gets no confirmation to merge", askedByScript.status === 403, String(askedByScript.status));
  // The pull request preview marks a draft ready and merges it, through the same confirmed routes.
  const previewId = await startTask("Review from the preview", [alpha]);
  await settled(previewId, "review");
  const previewPull = await linkPull(previewId, 8);
  const previewState = async () => (await api("GET", `/repos/${alpha.id}/pull-requests/${previewPull?.number}`)).body?.pull_request;
  const drafted = await previewState();
  await page.goto(`${base}/github/pulls?preview=${encodeURIComponent(`${drafted?.repository}/${previewPull?.number}`)}`);
  const actionsBox = page.getByRole("region", { name: "Pull request actions" });
  await actionsBox.waitFor({ timeout: 15000 });
  check("a draft previews with Mark ready and no Merge", drafted?.state === "draft" && (await actionsBox.getByRole("button", { name: "Mark ready" }).count()) === 1 && (await actionsBox.getByRole("button", { name: "Merge", exact: true }).count()) === 0, String(drafted?.state));
  await prView.shot("preview-draft");
  await actionsBox.getByRole("button", { name: "Mark ready" }).click();
  await actionsBox.getByRole("button", { name: "Merge", exact: true }).waitFor({ timeout: 15000 });
  check("Mark ready makes the pull request open, and the preview says so", (await previewState())?.state === "open" && (await page.getByRole("complementary", { name: "Preview" }).innerText()).includes("Open"));
  await prView.shot("preview-open");
  await actionsBox.getByRole("button", { name: "Merge", exact: true }).click();
  const previewDialog = page.getByRole("dialog", { name: "Merge the pull requests" });
  await previewDialog.waitFor({ timeout: 10000 });
  check("the preview's merge dialog names the pull request, the method and its head commit", (await previewDialog.innerText()).includes(`#${previewPull?.number}`) && /Merge 1 pull request: /.test(await previewDialog.innerText()) && /Head [0-9a-f]{12}/.test(await previewDialog.innerText()));
  await prView.shot("preview-merge-dialog");
  await previewDialog.getByRole("button", { name: "Cancel" }).click();
  await previewDialog.waitFor({ state: "detached", timeout: 10000 });
  check("cancelling the merge dialog merges nothing", (await previewState())?.state === "open", String((await previewState())?.state));
  await actionsBox.getByRole("button", { name: "Merge", exact: true }).click();
  await previewDialog.waitFor({ timeout: 10000 });
  await previewDialog.getByRole("button", { name: "Merge the pull request" }).click();
  await previewDialog.getByText("✓ Merged").waitFor({ timeout: 15000 });
  await previewDialog.getByRole("button", { name: "Close" }).click();
  await page.getByRole("complementary", { name: "Preview" }).getByText("Merged", { exact: true }).waitFor({ timeout: 15000 });
  check("a merge from the preview merges the pull request and shows Merged, with no merge button left and Copilot review blocked", (await previewState())?.state === "merged" && (await actionsBox.getByRole("button", { name: /^(Merge|Mark ready)/ }).count()) === 0 && (await actionsBox.getByRole("button", { name: "Copilot review", exact: true }).isDisabled()));
  await prView.shot("preview-merged");
  await page.goto(`${base}/tasks/${previewId}`);
  const mergedPull = page.getByRole("complementary", { name: "Task details" }).locator(`[data-pull="${previewPull.number}"] a[href*="pull="]`);
  await mergedPull.getByText("Merged", { exact: true }).waitFor({ timeout: 15000 });
  check("the task's Info panel agrees with the merged preview", !(await mergedPull.innerText()).includes("Open"), await mergedPull.innerText());
  // Its only pull request merged: the task is done by itself, and still takes a message.
  check("merging a task's last pull request makes the task done", (await settled(previewId, "done")) === "done");
  const doneGroup = page.getByRole("region", { name: "Current tasks" }).getByRole("group", { name: "Done" });
  await doneGroup.getByRole("link", { name: "Review from the preview" }).waitFor({ timeout: 15000 });
  await page.goto(`${base}/tasks/${previewId}?agent=${(await api("GET", `/sessions/${previewId}`)).body.agents[0].id}`);
  const doneBox = page.getByRole("combobox", { name: /^Message / });
  await doneBox.waitFor({ timeout: 15000 });
  check("a done task is in the Done group, its message box is open and it has no Stop task", (await doneBox.isEnabled()) && (await page.getByRole("button", { name: "Stop task" }).count()) === 0);
  await prView.shot("task-done");
  await doneBox.fill("One more thing on the greeting");
  await page.getByRole("button", { name: "Send", exact: true }).click();
  await prView.bodyHas("One more thing on the greeting", 15000);
  check("a message to a done task starts its agent again, and the task then stays to review", (await settled(previewId, "review")) === "review");
  await page.waitForTimeout(1000);
  check("without a new pull request it is not done again", (await api("GET", `/sessions/${previewId}`)).body.session.status === "review");
  check("the pull requests console is clean", prView.errors.length === 0, JSON.stringify(prView.errors).slice(0, 300));

  // ---- Current tasks: pin, archive, unarchive; the archived page.
  const list = await open(DESKTOP, "list");
  current = list;
  page = list.page;
  await page.goto(`${base}/`);
  const tasks = page.getByRole("region", { name: "Current tasks" });
  const rowOf = (title) => tasks.locator("div").filter({ has: page.getByRole("link", { name: title }) }).last();
  await tasks.getByRole("link", { name: "Write the release notes" }).waitFor({ timeout: 15000 });
  await rowOf("Write the release notes").getByRole("button", { name: "Pin to the top" }).click();
  const pinnedGroup = tasks.getByRole("group", { name: "Pinned" });
  const pinnedShown = await pinnedGroup.getByRole("link", { name: "Write the release notes" }).waitFor({ timeout: 10000 }).then(() => true, () => false);
  check("a pinned task moves to Pinned", pinnedShown && (await api("GET", `/sessions/${notesId}`)).body.session.pinned === true);
  await rowOf("Write the release notes").getByRole("button", { name: "Unpin" }).click();
  await page.waitForTimeout(500);
  check("Unpin takes it out of Pinned", (await api("GET", `/sessions/${notesId}`)).body.session.pinned === false);
  await rowOf("Tidy the notes").getByRole("button", { name: "Archive" }).click();
  let archived = false;
  for (let i = 0; i < 40 && !archived; i++) {
    archived = (await api("GET", `/sessions/${workId}`)).body.session.archived;
    if (!archived) await new Promise((r) => setTimeout(r, 250));
  }
  check("Archive archives the task", archived);
  check("a script cannot unarchive it", (await api("POST", `/sessions/${workId}/unarchive`, undefined, { stranger: true })).status === 403);
  await list.shot("archived-in-list");
  const archivedGroup = tasks.getByRole("group", { name: "Archived" });
  await archivedGroup.getByRole("button", { name: /^Archived/ }).click();
  await archivedGroup.getByRole("link", { name: "Tidy the notes" }).click();
  await page.waitForURL(new RegExp(`/tasks/${workId}`), { timeout: 10000 });
  const openedArchived = await archivedGroup.getByRole("link", { name: "Tidy the notes" }).getAttribute("aria-current");
  check(
    "an archived task opens from the left panel and stays archived",
    openedArchived === "page" && (await api("GET", `/sessions/${workId}`)).body.session.archived === true,
  );
  await list.shot("archived-task-open");
  await page.goto(`${base}/archived`);
  const archivedTable = page.getByRole("table", { name: "Archived tasks" });
  await archivedTable.getByText("Tidy the notes").waitFor({ timeout: 15000 });
  await archivedTable.getByRole("row").filter({ hasText: "Tidy the notes" }).getByRole("button", { name: "Unarchive" }).click();
  let restored = false;
  for (let i = 0; i < 40 && !restored; i++) {
    restored = !(await api("GET", `/sessions/${workId}`)).body.session.archived;
    if (!restored) await new Promise((r) => setTimeout(r, 250));
  }
  check("Unarchive on the archived page brings it back", restored);

  // ---- Archiving a task whose branch is merged offers to clean it up (workspace spec, section 2,
  // "Cleaning up merged work"). Every commit of the branch is in main, so nothing is unsaved.
  const branchExists = (path, branch) => {
    try {
      execFileSync("git", ["-C", path, "rev-parse", "--verify", "--quiet", `refs/heads/${branch}`], { stdio: "ignore" });
      return true;
    } catch {
      return false;
    }
  };
  const previewRepo = (await api("GET", `/sessions/${previewId}`)).body.repos.find((r) => r.name === "alpha-svc");
  runGit(previewRepo.path, "add", "--all");
  runGit(previewRepo.path, "commit", "--quiet", "--message", "Review from the preview");
  runGit(alpha.path, "merge", "--quiet", previewRepo.branch);
  runGit(alpha.path, "remote", "add", "origin", "https://example.invalid/alpha-svc.git");
  runGit(alpha.path, "update-ref", "refs/remotes/origin/main", "main");
  runGit(alpha.path, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main");
  await page.goto(`${base}/`);
  await tasks.getByRole("link", { name: "Review from the preview" }).waitFor({ timeout: 15000 });
  await rowOf("Review from the preview").getByRole("button", { name: "Archive" }).click();
  const offer = page.getByRole("dialog", { name: "Archive, and clean up 1 worktree and 1 branch?" });
  await offer.waitFor({ timeout: 15000 });
  const offerText = await offer.innerText();
  check(
    "archiving a merged task offers the clean-up, naming the branch, where it goes and why",
    offerText.includes(`Deletes the branch ${previewRepo.branch} on this machine (merged into main)`) &&
      (await offer.getByRole("checkbox").count()) === 0,
    offerText.slice(0, 400),
  );
  check("the offer archives nothing yet", (await api("GET", `/sessions/${previewId}`)).body.session.archived !== true);
  await list.shot("archive-cleanup-offer");
  await offer.getByRole("button", { name: "Archive and clean up" }).click();
  // The dialog closes at once; a notice at the bottom left says when the work ended.
  const offerGone = await offer.waitFor({ state: "detached", timeout: 2000 }).then(() => true, () => false);
  const cleaned = page.locator('[data-part="toasts"] [role="status"]').filter({ hasText: "Archived “Review from the preview”. Cleaned up 1 worktree and 1 branch." });
  await cleaned.waitFor({ timeout: 15000 });
  const noticeBox = await cleaned.boundingBox();
  check("Archive and clean up closes its dialog at once, and a notice at the bottom left says when it ended", offerGone && noticeBox.x < 100 && noticeBox.y > DESKTOP.height / 2, JSON.stringify({ offerGone, noticeBox }));
  await page.screenshot({ path: join(shots, "desk-archive-notice.png") });
  await page.setViewportSize(PHONE);
  const [phoneNotice, phoneDismiss, phoneBar] = await Promise.all([
    cleaned.boundingBox(),
    cleaned.getByRole("button", { name: "Dismiss notification" }).boundingBox(),
    page.getByRole("navigation", { name: "Sections" }).boundingBox(),
  ]);
  check(
    "on a phone the notice sits over the bottom bar, inside the screen, with a 44 px cross",
    phoneNotice.x >= 0 && phoneNotice.x + phoneNotice.width <= PHONE.width && phoneNotice.y + phoneNotice.height <= phoneBar.y && phoneDismiss.height >= 44 && phoneDismiss.width >= 44 && !(await overflows(page)),
    JSON.stringify({ phoneNotice, phoneDismiss, phoneBar }),
  );
  await page.screenshot({ path: join(shots, "phone-archive-notice.png") });
  await page.setViewportSize(DESKTOP);
  const previewAfter = (await api("GET", `/sessions/${previewId}`)).body;
  const previewChanges = (await api("GET", `/sessions/${previewId}/changes`)).body ?? [];
  check(
    "Archive and clean up archives the task, deletes its worktree and its branch, and it stays readable",
    previewAfter.session.archived === true &&
      !existsSync(previewRepo.path) &&
      !branchExists(alpha.path, previewRepo.branch) &&
      previewChanges[0]?.branch_deleted === true,
    JSON.stringify({ archived: previewAfter.session.archived, changes: previewChanges[0]?.branch_deleted }),
  );
  runGit(alpha.path, "remote", "remove", "origin");
  await page.goto(`${base}/archived`);
  const archivedPull = archivedTable.getByRole("row").filter({ hasText: "Review from the preview" });
  await archivedPull.waitFor({ timeout: 15000 });
  check("the archived task still shows the pull request linked to it", (await archivedPull.innerText()).includes(`alpha-svc #${previewPull.number} · linked`), await archivedPull.innerText());
  await page.goto(`${base}/tasks/${previewId}/changes`);
  await page.getByText("deleted: its changes are no longer on this machine").first().waitFor({ timeout: 15000 });
  check("the archived task's changes say its branch was deleted", true);
  const cleanupToken = await fetch(`${base}/api/v1/confirmations`, {
    method: "POST",
    headers: { "content-type": "application/json", origin: base },
    body: JSON.stringify({ action: "clean_up", scope: { scope: "unused" }, items: [], discard_unsaved: false }),
  });
  check("a script gets no confirmation to clean up", cleanupToken.status === 403, String(cleanupToken.status));

  // ---- Archiving a task that is not merged but has containers offers those alone (workspace spec,
  // section 2, "Containers of a task").
  const databaseId = await startTask("Try a database", [alpha]);
  await settled(databaseId, "review");
  const databaseRepo = (await api("GET", `/sessions/${databaseId}`)).body.repos[0];
  const [shopDb, shopCache] = ["1".repeat(64), "2".repeat(64)];
  container.put(shopDb, { session: databaseId, name: "shop-db-1", rm: true });
  container.put(shopCache, { session: databaseId, name: "shop-cache-1" });
  container.put("3".repeat(64), { session: "01ARZ3NDEKTSV4RRFFQ69G5FAV", name: "someone-elses" });
  await page.goto(`${base}/`);
  await tasks.getByRole("link", { name: "Try a database" }).waitFor({ timeout: 15000 });
  await rowOf("Try a database").getByRole("button", { name: "Archive" }).click();
  const containerOffer = page.getByRole("dialog", { name: "Archive and clean up?" });
  await containerOffer.waitFor({ timeout: 15000 });
  const containerText = await containerOffer.innerText();
  const boxOf = (dialog, name) => dialog.getByRole("checkbox", { name: `Remove the container ${name}` });
  check(
    "archiving a task that is not merged offers its containers alone, unticked, and says what is lost",
    (await containerOffer.getByRole("checkbox").count()) === 2 &&
      !(await boxOf(containerOffer, "shop-db-1").isChecked()) &&
      !(await boxOf(containerOffer, "shop-cache-1").isChecked()) &&
      containerText.includes("The data inside a removed container is lost") &&
      containerText.includes("its anonymous volumes may be deleted with it") &&
      !containerText.includes(databaseRepo.branch),
    containerText.slice(0, 500),
  );
  check("nothing can be cleaned up before a container is ticked", await containerOffer.getByRole("button", { name: "Archive and clean up" }).isDisabled());
  await boxOf(containerOffer, "shop-db-1").check();
  const oneContainer = page.getByRole("dialog", { name: "Archive, and clean up 1 container?" });
  await oneContainer.waitFor({ timeout: 5000 });
  await list.shot("archive-containers");
  await oneContainer.getByRole("button", { name: "Archive and clean up" }).click();
  await page.locator('[data-part="toasts"] [role="status"]').filter({ hasText: "Archived “Try a database”. Cleaned up 1 container." }).waitFor({ timeout: 15000 });
  check(
    "only the ticked container is removed, and the worktree and its branch stay",
    !container.exists(shopDb) && container.exists(shopCache) && existsSync(databaseRepo.path) && branchExists(alpha.path, databaseRepo.branch),
  );

  // ---- Settings, Worktrees, on a phone: Clean up what no active task uses; the rest is skipped
  // with its reason, and a branch that is not merged stays.
  const leftoverId = await startTask("Leave a draft behind", [alpha]);
  await settled(leftoverId, "review");
  const leftover = (await api("GET", `/sessions/${leftoverId}`)).body.repos[0];
  runGit(leftover.path, "commit", "--allow-empty", "-m", "Unpushed work on the branch");
  const keptTip = runGit(leftover.path, "rev-parse", "HEAD");
  await api("POST", `/sessions/${leftoverId}/archive`);
  const mixedId = await startTask("Keep a detached commit and a draft", [alpha]);
  await settled(mixedId, "review");
  const mixed = (await api("GET", `/sessions/${mixedId}`)).body.repos[0];
  runGit(mixed.path, "switch", "--detach");
  runGit(mixed.path, "commit", "--allow-empty", "-m", "Detached work");
  await api("POST", `/sessions/${mixedId}/archive`);
  // The list's own page at a phone's width: the server pairs at most 16 browsers.
  const cleanupPhone = list;
  await page.setViewportSize(PHONE);
  await page.goto(`${base}/settings/worktrees`);
  const listedBranch = page.getByText(leftover.branch, { exact: true });
  await listedBranch.waitFor({ timeout: 15000 });
  const listedWorktree = listedBranch.locator("xpath=../..");
  check(
    "Settings lists the archived worktree and omits the one already cleaned up",
    (await page.getByText(previewRepo.branch, { exact: true }).count()) === 0 &&
      await listedWorktree.getByText("idle", { exact: true }).isVisible() &&
      await listedWorktree.getByText("1 uncommitted file and 1 unpushed commit", { exact: true }).isVisible(),
  );
  await page.getByRole("button", { name: "Clean up", exact: true }).click();
  const planDialog = page.getByRole("dialog");
  await planDialog.waitFor({ timeout: 15000 });
  const discardFiles = planDialog.getByRole("checkbox", { name: /uncommitted files/ });
  const discardCommits = planDialog.getByRole("checkbox", { name: /unpushed commits/ });
  check("neither kind of unsaved work is selected by default", !(await discardFiles.isChecked()) && !(await discardCommits.isChecked()));
  await discardFiles.check();
  const mixedRow = planDialog.getByRole("listitem").filter({ hasText: mixed.branch });
  check("including files keeps a worktree with a detached commit excluded", (await mixedRow.innerText()).includes("Excluded"));
  await planDialog.getByText(/^Left as they are/).click();
  const planned = await planDialog.innerText();
  check(
    "Settings' clean-up lists the archived task's worktree, keeps its branch, and folds what it skips with the reason",
    planned.includes(`Keeps the branch ${leftover.branch}`) && planned.includes("its task is not archived") &&
      !planned.includes("in use: its task is not archived"),
    planned.slice(0, 400),
  );
  check("the clean-up dialog never scrolls sideways on a phone", !(await overflows(cleanupPhone.page)) && await planDialog.evaluate((el) => el.scrollWidth <= el.clientWidth));
  const cacheBox = boxOf(planDialog, "shop-cache-1");
  check(
    "Settings lists the container of the archived task, unticked, and not one of a session Calin does not know",
    !(await cacheBox.isChecked()) && planned.includes("Try a database") && !planned.includes("someone-elses"),
  );
  await cacheBox.scrollIntoViewIfNeeded();
  const cacheTarget = await planDialog.locator("label").filter({ hasText: "shop-cache-1" }).boundingBox();
  check("a container's box is a 44 px target on a phone", cacheTarget.height >= 44, JSON.stringify(cacheTarget));
  await cacheBox.check();
  await cleanupPhone.shot("settings-cleanup");
  await planDialog.getByRole("button", { name: "Clean up", exact: true }).click();
  const phoneDone = cleanupPhone.page.getByRole("dialog", { name: "Clean-up done" });
  await phoneDone.waitFor({ timeout: 15000 });
  await cleanupPhone.shot("settings-cleanup-done");
  check(
    "the container ticked in Settings is removed, and the one it did not list is left",
    !container.exists(shopCache) && container.exists("3".repeat(64)) && (await phoneDone.innerText()).includes("Container removed"),
  );
  check(
    "file-only cleanup removes the archived worktree and preserves its unpushed commit",
    !existsSync(leftover.path) && runGit(alpha.path, "rev-parse", `refs/heads/${leftover.branch}`) === keptTip,
  );
  check("the worktree with both risks stays on disk", existsSync(mixed.path) && existsSync(join(mixed.path, "calin-mock-notes.md")));
  check("the clean-up console is clean", cleanupPhone.errors.length === 0, JSON.stringify(cleanupPhone.errors).slice(0, 300));
  await phoneDone.getByRole("button", { name: "Close" }).click();
  await listedBranch.waitFor({ state: "detached", timeout: 15000 });
  await page.setViewportSize(DESKTOP);

  const previewLead = previewAfter.agents.find((agent) => agent.role === "lead");
  await page.goto(`${base}/tasks/${previewId}?agent=${previewLead.id}`);
  const followUp = "Continue the merged task";
  await page.getByRole("combobox", { name: /^Message / }).fill(followUp);
  await page.getByRole("button", { name: "Send", exact: true }).click();
  await list.bodyHas(followUp, 15000);
  const continued = await settled(previewId, "review");
  check(
    "sending from the archived conversation continues the cleaned task on a fresh branch",
    continued === "review" &&
      !(await api("GET", `/sessions/${previewId}`)).body.session.archived &&
      existsSync(join(previewRepo.path, "calin-mock-notes.md")) &&
      runGit(previewRepo.path, "branch", "--show-current").trim() === previewRepo.branch &&
      runGit(previewRepo.path, "rev-parse", "HEAD") === runGit(alpha.path, "rev-parse", "main"),
    continued,
  );

  // ---- Settings: a change is saved and kept across a reload.
  await page.goto(`${base}/settings/behaviour`);
  const defaults = page.getByRole("group", { name: "Default permissions" });
  await defaults.waitFor({ timeout: 15000 });
  await defaults.getByRole("button", { name: "Accept edits", exact: true }).click();
  await page.keyboard.press("Control+KeyS");
  await page.getByRole("status").filter({ hasText: /saved/i }).first().waitFor({ timeout: 10000 });
  check("Ctrl+S saves a settings change on the server", (await api("GET", "/settings")).body.default_permission_mode === "accept_edits");
  await page.reload();
  await defaults.waitFor({ timeout: 15000 });
  check(
    "the saved setting is shown after a reload",
    (await defaults.getByRole("button", { name: "Accept edits", exact: true }).getAttribute("aria-pressed")) === "true",
  );
  await page.goto(`${base}/new`);
  await taskPrompt(page).waitFor();
  await page.waitForTimeout(500);
  check(
    "a new task starts with the default permissions saved",
    (await page.getByRole("group", { name: "Permissions" }).getByRole("button", { name: "Accept edits", exact: true }).getAttribute("aria-pressed")) === "true",
  );

  // ---- Settings, Agents: what Claude Code has is listed, and a role can run as one of its agents.
  await page.goto(`${base}/settings/agents`);
  const catalog = page.getByRole("region", { name: "Agents and skills" });
  await catalog.waitFor({ timeout: 15000 });
  await catalog.getByText("Reviews the e2e diff.").waitFor({ timeout: 10000 });
  check("Settings lists an agent and a skill with their descriptions", (await catalog.innerText()).includes("Does the e2e thing."));
  const planner = page.getByRole("region", { name: "Roles" }).locator("div").filter({ hasText: /^planner/ }).first();
  await planner.getByRole("button", { name: "Edit", exact: true }).click();
  await page.getByRole("group", { name: "Agent of planner" }).getByRole("button", { name: "e2e-reviewer", exact: true }).click();
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await page.getByRole("status").filter({ hasText: /saved/i }).first().waitFor({ timeout: 10000 });
  const plannerRole = (await api("GET", "/settings")).body.roles.find((role) => role.name === "planner");
  check("a role's agent is saved on the server", plannerRole.agent === "e2e-reviewer");
  await page.reload();
  await page.getByRole("region", { name: "Roles" }).getByText(/agent e2e-reviewer/).waitFor({ timeout: 15000 });
  check("the saved agent is shown after a reload", true);

  // ---- Settings, Agents: what a role is told, and the team's limits.
  const roles = page.getByRole("region", { name: "Roles" });
  await roles.locator("div").filter({ hasText: /^planner/ }).first().getByRole("button", { name: "Edit", exact: true }).click();
  await page.getByRole("button", { name: "What planner is told", exact: true }).click();
  const told = page.locator("pre").filter({ hasText: "## Your role: planner" }).first();
  await told.waitFor({ timeout: 10000 });
  const toldText = await told.innerText();
  check("the planner's preview shows its team and its role", toldText.includes("## Your team") && toldText.includes("Runners:"));
  await page.getByRole("group", { name: "Told as" }).getByRole("button", { name: "A child", exact: true }).click();
  await page.locator("pre").filter({ hasText: "You are a child session" }).first().waitFor({ timeout: 10000 });
  check("the preview as a child says it is one", true);
  const children = page.getByRole("textbox", { name: "Children running at once" });
  const threshold = page.getByRole("textbox", { name: "Suggest compaction above" });
  check("compaction suggestions default to 25 percent", (await threshold.inputValue()) === "25");
  await threshold.fill("40");
  await children.fill("5");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await page.getByRole("status").filter({ hasText: /saved/i }).first().waitFor({ timeout: 10000 });
  check("the team's limit of children is saved on the server", (await api("GET", "/settings")).body.max_children === 5);
  check("the compaction threshold is saved on the server", (await api("GET", "/settings")).body.compaction_threshold_percent === 40);
  check("the Agents page does not scroll sideways at desk width", !(await overflows(page)));

  // ---- Settings, Agents: a file opens at full size, in the address, with its editor links.
  const reviewerRow = page.getByRole("region", { name: "Agents and skills" }).locator("div").filter({ hasText: /^e2e-reviewer/ }).first();
  const zedLink = reviewerRow.getByRole("link", { name: "Open in Zed" });
  check("an agent's row links to Zed with its file", /^zed:\/\/file\/.*\/claude\/agents\/e2e-reviewer\.md$/.test((await zedLink.getAttribute("href")) ?? ""));
  await reviewerRow.getByRole("link", { name: "Open", exact: true }).click();
  const fileDialog = page.getByRole("dialog", { name: "e2e-reviewer, full size" });
  await fileDialog.getByText("Reads the whole file.").waitFor({ timeout: 10000 });
  check("an agent's file opens at full size, rendered, with its front matter", (await fileDialog.locator("strong").innerText()) === "whole" && (await fileDialog.getByLabel("Front matter").innerText()).includes("name: e2e-reviewer"));
  check("the open file is in the address", new URL(page.url()).searchParams.get("open") === "agent/user/e2e-reviewer");
  check("the dialog has both editor links", (await fileDialog.getByRole("link", { name: "Open in VS Code" }).getAttribute("href"))?.startsWith("vscode://file/") === true);
  await list.shot("agent-file");
  await fileDialog.getByRole("button", { name: "Raw", exact: true }).click();
  check("Raw shows the exact text", (await fileDialog.getByLabel("Raw text").innerText()).startsWith("---\nname: e2e-reviewer"));
  await page.reload();
  await page.getByRole("dialog", { name: "e2e-reviewer, full size" }).getByText("Reads the whole file.").waitFor({ timeout: 15000 });
  check("a reload opens the same file", true);
  await page.setViewportSize(PHONE);
  await page.getByRole("dialog", { name: "e2e-reviewer, full size" }).getByText("Reads the whole file.").waitFor({ timeout: 10000 });
  // The phone layout may still be replacing the desk dialog: it has no box for a moment.
  let phoneCard;
  for (let i = 0; i < 50 && (phoneCard = await page.getByRole("dialog", { name: "e2e-reviewer, full size" }).boundingBox())?.width !== PHONE.width; i++) await page.waitForTimeout(100);
  check("the file fills the screen on a phone and does not scroll sideways", phoneCard?.width === PHONE.width && !(await overflows(page)));
  await list.shot("agent-file-phone");
  await page.setViewportSize(DESKTOP);
  await page.keyboard.press("Escape");
  await page.getByRole("dialog").waitFor({ state: "detached", timeout: 10000 });
  check("Escape closes the file and takes it out of the address", new URL(page.url()).searchParams.get("open") === null);

  // ---- Search: CTRL K, a task by its words, Enter opens it, Esc goes back.
  await page.goto(`${base}/archived`);
  await page.locator("main").waitFor();
  await page.keyboard.press("Control+k");
  await page.waitForURL(`${base}/search`, { timeout: 10000 });
  const search = page.getByRole("combobox", { name: /^Search/ });
  await search.fill("release notes");
  await page.getByRole("listbox", { name: "Results" }).getByRole("option").first().waitFor({ timeout: 10000 });
  check("search finds a task by the words of its title", (await page.getByRole("listbox", { name: "Results" }).innerText()).includes("Write the release notes"));
  await search.press("Enter");
  await page.waitForURL(new RegExp(`/tasks/${notesId}`), { timeout: 10000 });
  check("Enter opens the result's address", true);
  await page.keyboard.press("Control+k");
  await page.waitForURL(`${base}/search`, { timeout: 10000 });
  await page.getByRole("combobox", { name: /^Search/ }).press("Escape");
  await page.waitForURL(new RegExp(`/tasks/${notesId}`), { timeout: 10000 });
  check("Esc returns where the user was", true);
  check("the list, settings and search console is clean", list.errors.length === 0, JSON.stringify(list.errors).slice(0, 300));

  // ---- A browser that is not paired reads but cannot act; once paired with a link, it can.
  const stranger = await open(DESKTOP, "stranger", { paired: false });
  current = stranger;
  page = stranger.page;
  await page.goto(`${base}/tasks/${askId}?agent=${askDetail.agents[0].id}`);
  await stranger.bodyHas("Add a health check endpoint", 15000);
  check("a browser that is not paired is told it cannot write to an agent", /need a paired browser/i.test(await page.locator("main").innerText()));
  await page.goto(`${base}/settings/behaviour`);
  await page.getByRole("group", { name: "Default permissions" }).waitFor({ timeout: 15000 });
  check("nor save settings", /not paired/i.test(await page.locator("main").innerText()));
  const strangerArchive = await page.evaluate(
    (id) => fetch(`/api/v1/sessions/${id}/archive`, { method: "POST" }).then((r) => r.status),
    questionId,
  );
  check("the server refuses its archive", strangerArchive === 403, String(strangerArchive));

  // The first browser makes a pairing link; the stranger opens it and pairs on a press (GitHub
  // work spec, section 7). What the server says of the stranger, with the key it keeps, if any.
  const strangerStatus = () =>
    page.evaluate(() => {
      const key = JSON.parse(localStorage.getItem("calin.browserKey.v1") ?? "null");
      const headers = typeof key === "string" ? { "x-calin-browser-key": key } : {};
      return fetch("/api/v1/browser", { headers }).then((r) => r.json());
    });
  await list.page.goto(`${base}/settings/browser`);
  await list.page.getByRole("button", { name: "Make a pairing link" }).click();
  const linkText = list.page.locator('[data-part="pairing-link"]');
  await linkText.waitFor({ timeout: 10000 });
  const link = (await linkText.innerText()).trim();
  const linkCode = new URLSearchParams(new URL(link).hash.slice(1)).get("code");
  check("a paired browser makes a pairing link with the code after #", link === `${base}/pair#code=${linkCode}` && /^[A-Z2-9]{8}$/.test(linkCode ?? ""), link);
  check("and its QR code", (await list.page.locator('svg[data-part="pairing-qr"]').count()) === 1);
  await list.shot("pairing-link");
  await page.goto(link);
  await stranger.bodyHas("With Calin at", 15000);
  check("the link's page takes the code out of the address", new URL(page.url()).hash === "", page.url());
  check("opening the link pairs nothing by itself", (await strangerStatus()).paired === false);
  await stranger.shot("pair");
  // A phone that is not paired: the same link fills its field and pairs nothing either, and its
  // Settings, This browser says it is not paired and takes a code.
  const strangerPhone = await open(PHONE, "stranger-phone", { paired: false });
  await strangerPhone.page.goto(link);
  await strangerPhone.page.getByRole("button", { name: "Pair this browser" }).waitFor({ timeout: 15000 });
  check("on a phone the link's page fills in the code", (await strangerPhone.page.getByRole("textbox", { name: "Pairing code" }).inputValue()) === linkCode);
  await strangerPhone.shot("pair");
  await strangerPhone.page.goto(`${base}/settings/browser`);
  await strangerPhone.bodyHas("Not paired.", 15000);
  check("a browser that is not paired is offered a code field in Settings", (await strangerPhone.page.getByRole("textbox", { name: "Pairing code" }).count()) === 1);
  check("no page of a browser that is not paired scrolls sideways", !(await overflows(strangerPhone.page)));
  await strangerPhone.shot("settings-browser");
  await strangerPhone.page.context().close();
  await page.goto(`${base}/settings/browser`);
  await stranger.bodyHas("Not paired.", 15000);
  await stranger.shot("settings-browser");
  await page.goto(link);
  await page.getByRole("button", { name: "Pair this browser" }).waitFor({ timeout: 15000 });
  await page.getByRole("button", { name: "Pair this browser" }).click();
  await page.waitForURL(`${base}/`, { timeout: 10000 });
  check("pressing Pair pairs the browser and opens the task list", (await strangerStatus()).paired === true);
  const reused = await fetch(`${base}/api/v1/browser/pair`, {
    method: "POST",
    headers: { origin: base, "content-type": "application/json" },
    body: JSON.stringify({ code: linkCode }),
  });
  check("the link's code pairs no other browser", reused.status === 403, String(reused.status));
  const laterTasks = page.getByRole("region", { name: "Current tasks" });
  await laterTasks.getByRole("link", { name: "Which database should we use? demo: ask" }).first().waitFor({ timeout: 15000 });
  await laterTasks
    .locator("div")
    .filter({ has: page.getByRole("link", { name: "Which database should we use? demo: ask" }) })
    .last()
    .getByRole("button", { name: "Archive" })
    .click();
  let laterArchived = false;
  for (let i = 0; i < 40 && !laterArchived; i++) {
    laterArchived = (await api("GET", `/sessions/${questionId}`)).body.session.archived;
    if (!laterArchived) await new Promise((r) => setTimeout(r, 250));
  }
  check("the browser paired with the link can archive", laterArchived);

  // The first browser lists both, revokes the one paired with the link, and that one is refused
  // at once (GitHub work spec, section 7.2). Its id, as the server lists it to itself.
  const strangerId = await page.evaluate(() => {
    const key = JSON.parse(localStorage.getItem("calin.browserKey.v1") ?? "null");
    return fetch("/api/v1/browsers", { headers: { "x-calin-browser-key": key } })
      .then((r) => r.json())
      .then((listed) => listed.find((one) => one.current)?.id);
  });
  await list.page.goto(`${base}/settings/browser`);
  const devices = list.page.locator('[data-part="device"]');
  await devices.first().waitFor({ timeout: 15000 });
  const strangerRow = list.page.locator(`[data-part="device"][data-device-id="${strangerId}"]`);
  await strangerRow.waitFor({ timeout: 10000 });
  check("the first browser lists itself and the browser paired with the link", (await devices.count()) >= 2 && (await list.page.locator('[data-part="device"]', { hasText: "This browser" }).count()) === 1, String(await devices.count()));
  check("and says the other was paired with a code", /Paired with a code/.test(await strangerRow.innerText()));
  await list.shot("devices");
  await strangerRow.getByRole("button", { name: /^Revoke / }).click();
  const revokeDialog = list.page.getByRole("dialog");
  await revokeDialog.waitFor({ timeout: 10000 });
  await list.shot("revoke-dialog");
  await revokeDialog.getByRole("button", { name: "Revoke the browser" }).click();
  await strangerRow.waitFor({ state: "detached", timeout: 10000 });
  check("revoking it takes it off the list", true);
  check("the revoked browser is not paired any more", (await strangerStatus()).paired === false);
  const revokedArchive = await page.evaluate((id) => {
    const key = JSON.parse(localStorage.getItem("calin.browserKey.v1") ?? "null");
    return fetch(`/api/v1/sessions/${id}/unarchive`, {
      method: "POST",
      headers: { "x-calin-browser-key": key },
    }).then((r) => r.status);
  }, questionId);
  check("and the server refuses what it could do a moment ago", revokedArchive === 403, String(revokedArchive));
  const unexpected = (errors) => errors.filter((e) => !/403|Failed to load resource/.test(e));
  check("the console of the browser that is not paired has no unexpected error", unexpected(stranger.errors).length === 0, JSON.stringify(unexpected(stranger.errors)).slice(0, 300));

  // ---- Phone: the inbox, a task, each section of the bottom bar; nothing scrolls sideways.
  const phone = await open(PHONE, "phone");
  current = phone;
  page = phone.page;
  const wide = [];
  await page.goto(`${base}/`);
  const phoneNotes = page.getByRole("link", { name: "Write the release notes" }).first();
  await phoneNotes.waitFor({ timeout: 15000 });
  check("the task title remains a 44 px touch target", (await phoneNotes.boundingBox()).height >= 44);
  const phoneTime = activeTime(phoneNotes.locator(".."));
  const notesTime = await phoneTime.innerText();
  check("active time is visible in the phone task list", await phoneTime.isVisible() && /\d/.test(notesTime), notesTime);
  check("a long task duration fits on a phone", await fitsLongDuration(phoneNotes.locator("..")));
  await phone.shot("inbox");
  if (await overflows(page)) wide.push("/");
  await phoneNotes.click();
  await page.waitForURL(new RegExp(`/tasks/${notesId}`), { timeout: 10000 });
  await agentLink(page).waitFor({ timeout: 15000 });
  check("on a phone a task opens on its graph", true);
  check("the single agent on the phone graph shows the task's active time", await activeTime(agentLink(page)).innerText() === notesTime, notesTime);
  await phone.shot("task");
  if (await overflows(page)) wide.push("task");
  const retryRepo = await repo("retry-api", { "README.md": "# Retry\n" });
  const away = `${retryRepo.path}.away`;
  renameSync(retryRepo.path, away);
  const retryId = await startTask("Pick a queue. demo: ask", [retryRepo]);
  check("a missing clone fails the session before an agent starts", (await settled(retryId, "failed")) === "failed");
  renameSync(away, retryRepo.path);
  await page.goto(`${base}/tasks/${retryId}`);
  const failedNode = page.locator(`[data-node="session:${retryId}"]`);
  await failedNode.getByText(/could not prepare repo retry-api/).waitFor({ timeout: 15000 });
  const retry = failedNode.getByRole("button", { name: "Retry", exact: true });
  await retry.scrollIntoViewIfNeeded();
  await phone.shot("retry");
  const retryTarget = await retry.boundingBox();
  check("a failed phone card without a conversation shows its reason and a 44 px Retry button", (await failedNode.getByRole("link").count()) === 0 && retryTarget.height >= 44 && retryTarget.width >= 44 && !(await overflows(page)));
  await retry.click();
  await agentLink(page).waitFor({ timeout: 15000 });
  check("Retry prepares the repo and runs the original question in the same session", (await settled(retryId, "waiting")) === "waiting" && page.url() === `${base}/tasks/${retryId}` && (await retry.count()) === 0 && (await api("GET", `/sessions/${retryId}`)).body.repos[0]?.repo_id === retryRepo.id);
  await api("POST", `/sessions/${retryId}/stop`);
  for (const tool of ["changes", "terminal", "editor"]) {
    await page.goto(`${base}/tasks/${notesId}/${tool}`);
    await page.locator("main").waitFor();
    await page.waitForTimeout(800);
    if (await overflows(page)) wide.push(tool);
  }
  await page.goto(`${base}/tasks/${workId}/editor?file=alpha-svc/README.md`);
  await page.getByRole("button", { name: "Preview Markdown" }).click();
  const phoneMarkdown = await page
    .locator('[data-part="markdown-preview"]')
    .innerText({ timeout: 10000 })
    .catch(() => "");
  check("on a phone the editor previews a Markdown file", phoneMarkdown.includes("alpha service"));
  await checkCodeSample(page, PHONE.width);
  await phone.shot("editor-markdown-preview");
  if (await overflows(page)) wide.push("editor-markdown-preview");
  const sections = page.getByRole("navigation", { name: "Sections" });
  for (const [label, path] of [
    ["GitHub", "/github/pulls"],
    ["New task", "/new"],
    ["Search", "/search"],
    ["Settings", "/settings"],
  ]) {
    await sections.getByRole("link", { name: label }).click();
    await page.waitForURL(`${base}${path}`, { timeout: 10000 });
    await page.waitForTimeout(800);
    if (await overflows(page)) wide.push(path);
    await phone.shot(label.toLowerCase().replace(/\s+/g, "-"));
  }
  check("each section of the phone's bottom bar opens its page", true);
  // Start a task on a phone and allow its requests from the conversation.
  await sections.getByRole("link", { name: "New task" }).click();
  const phoneTask = taskPrompt(page);
  await phoneTask.fill("Check with $");
  await checkTaskPicker(phone, PHONE);
  await skillOption(page).click();
  check("choosing a skill on a phone keeps the prefix", (await phoneTask.inputValue()) === "Check with $e2e-skill ");
  await phoneTask.fill("Rename the health route");
  await page.getByRole("group", { name: "Permissions" }).getByRole("button", { name: "Ask", exact: true }).click();
  await page.getByRole("button", { name: /^Start/ }).click();
  await page.waitForURL(/\/tasks\/[^/?]+/, { timeout: 15000 });
  const phoneId = taskOf(page.url());
  await leadChat(page);
  for (let i = 0; i < 2; i++) {
    await page.getByRole("button", { name: "Allow once" }).first().waitFor({ timeout: 20000 });
    if (i === 0) {
      await phone.shot("permission");
      if (await overflows(page)) wide.push("permission");
    }
    await page.getByRole("button", { name: "Allow once" }).first().click();
    await page.waitForTimeout(400);
  }
  check("on a phone a task starts and its permissions are answered", (await settled(phoneId, "review")) === "review");

  // A question, answered on a phone.
  await page.goto(`${base}/new`);
  await taskPrompt(page).fill("Which queue should we use? demo: ask");
  await page.getByRole("group", { name: "Permissions" }).getByRole("button", { name: "Autonomous", exact: true }).click();
  await page.getByRole("button", { name: /^Start/ }).click();
  await page.waitForURL(/\/tasks\/[^/?]+/, { timeout: 15000 });
  const phoneQuestion = taskOf(page.url());
  await leadChat(page);
  await page.getByRole("textbox", { name: "Another answer" }).fill("The durable one");
  await page.getByRole("button", { name: "Answer", exact: true }).click();
  check("on a phone a question is answered and the task moves on", (await settled(phoneQuestion, "review")) === "review");
  // A usage limit on a phone: the field, then the card that says when the task continues.
  await page.goto(`${base}/new`);
  await taskPrompt(page).fill("Tune the parser. demo: limit");
  await page.getByRole("group", { name: "Permissions" }).getByRole("button", { name: "Autonomous", exact: true }).click();
  await page.getByRole("checkbox", { name: "Continue when usage is back" }).waitFor({ timeout: 15000 });
  check("on a phone the new task page does not scroll sideways with the options", !(await overflows(page)));
  await page.getByRole("checkbox", { name: "Continue when usage is back" }).scrollIntoViewIfNeeded();
  await phone.shot("new-task-limit");
  await page.getByRole("button", { name: /^Start/ }).click();
  await page.waitForURL(/\/tasks\/[^/?]+/, { timeout: 15000 });
  const phoneLimit = taskOf(page.url());
  await settled(phoneLimit, "waiting");
  await leadChat(page);
  await page.getByText(/Continues automatically at/).waitFor({ timeout: 15000 });
  check("on a phone the usage-limit card does not scroll sideways", !(await overflows(page)));
  await phone.shot("limit-waiting");
  check("on a phone a task continues by itself at its limit", (await settled(phoneLimit, "review")) === "review");
  await page.getByRole("combobox", { name: /^Message / }).waitFor({ timeout: 15000 });
  const phoneModel = page.getByRole("button", { name: /^model: / });
  await phoneModel.waitFor({ timeout: 15000 });
  check("on a phone the message box's tool row does not scroll sideways", !(await overflows(page)));
  const phoneTools = await page.locator('[data-part="composer-tools"] button').evaluateAll((els) => els.map((el) => [el.getAttribute("aria-label") ?? el.textContent.trim(), el.getBoundingClientRect().height, el.getBoundingClientRect().width]));
  check("on a phone each control of the tool row is a 44 px target", phoneTools.length >= 3 && phoneTools.every(([, h, w]) => h >= 44 && w >= 44 - 1), JSON.stringify(phoneTools));
  await phone.shot("task-message-box");
  await phoneModel.click();
  const phoneChoice = secondModel(page);
  await phoneChoice.waitFor({ timeout: 15000 });
  let choiceBox = null;
  for (let i = 0; i < 20 && choiceBox === null; i++) {
    if (i > 0) await page.waitForTimeout(100);
    choiceBox = await phoneChoice.boundingBox({ timeout: 1500 }).catch(() => null);
  }
  const choiceOverflows = await overflows(page);
  check("a phone can reach the model choices without sideways scrolling", choiceBox?.height >= 44 && choiceBox.x >= 0 && choiceBox.x + choiceBox.width <= PHONE.width && !choiceOverflows, JSON.stringify({ choiceBox, choiceOverflows }));
  await phoneChoice.click();
  await page.getByRole("button", { name: `model: ${second.label}`, exact: true }).waitFor({ timeout: 15000 });
  // Back, on the phone's top bar, leads from a task to the inbox; the browser's Back returns.
  const inConversation = page.url();
  await page.getByRole("banner").getByRole("link", { name: /^Back/ }).click();
  await page.waitForURL(`${base}/`, { timeout: 10000 });
  await page.goBack();
  await page.waitForURL(inConversation, { timeout: 10000 });
  check("on a phone Back leads to the inbox, and the browser's Back to the conversation again", true);

  // A queued message taken back on a phone, where there is no Arrow key: the pencil on it.
  const phonePonder = await startTask("Think it over on the phone. demo: ponder");
  await page.goto(`${base}/tasks/${phonePonder}`);
  await agentLink(page).click();
  const phoneBox = page.getByRole("combobox", { name: /^Message / });
  await phoneBox.waitFor({ timeout: 15000 });
  await phone.bodyHas("Thinking it over", 15000);
  await phoneBox.fill("Keep the old name.");
  await page.getByRole("button", { name: "Send", exact: true }).click();
  const phoneEdit = page.getByRole("button", { name: "Edit this queued message" });
  await phoneEdit.waitFor({ timeout: 15000 });
  await phoneEdit.scrollIntoViewIfNeeded();
  const editTarget = await phoneEdit.boundingBox();
  check(
    "on a phone the queued message has an Edit button of 44 px, and the page does not scroll sideways",
    editTarget.height >= 44 && editTarget.width >= 44 && !(await overflows(page)),
    JSON.stringify(editTarget),
  );
  await phone.shot("edit-queued");
  await phoneEdit.click();
  await page.waitForFunction(() => document.querySelector('textarea[aria-label^="Message "]')?.value === "Keep the old name.", null, { timeout: 15000 }).catch(() => {});
  check(
    "on a phone the Edit button puts the queued message back in the box",
    (await phoneBox.inputValue()) === "Keep the old name." && (await phoneEdit.count()) === 0,
    await phoneBox.inputValue(),
  );
  await api("POST", `/sessions/${phonePonder}/stop`);

  // Changes and a line comment, on a phone.
  const phoneWork = await startTask("Tidy the phone notes", [beta]);
  await settled(phoneWork, "review");
  await page.goto(`${base}/tasks/${phoneWork}/changes`);
  await compare("beta-web").selectOption("main");
  await phone.bodyHas("Changes against main", 15000);
  check("a phone can compare against a local branch without a remote", await compare("beta-web").inputValue() === "main");
  await page.getByText("calin-mock-notes.md").first().click();
  await page.waitForURL(/[?&]file=/, { timeout: 10000 });
  const phoneLine = page.locator("main button.bg-diff-added-bg").first();
  await phoneLine.waitFor({ timeout: 15000 });
  await phoneLine.click();
  await page.getByRole("textbox", { name: "Comment on this line" }).fill("Shorter, please.");
  await page.getByRole("button", { name: "Add comment" }).click();
  await sendReview(phone);
  if (await overflows(page)) wide.push("changes with a comment");
  await phone.shot("line-comment");
  const phoneLead = (await api("GET", `/sessions/${phoneWork}`)).body.agents[0].id;
  await page.goto(`${base}/tasks/${phoneWork}?agent=${phoneLead}`);
  check("on a phone a line comment reaches the agent", await phone.bodyHas("Shorter, please.", 15000).then(() => true, () => false));
  // The context's breakdown is a section under the header on a phone, and nothing scrolls sideways.
  await page.getByRole("button", { name: /\d+k \/ \d+k/ }).click({ timeout: 10000 }).catch(() => {});
  check("on a phone the context opens as a section under the header", await page.locator('section[aria-label="Context"]').isVisible());
  if (await overflows(page)) wide.push("context");
  await phone.shot("context");

  // The GitHub preview and a comment, on a phone.
  await page.goto(`${base}/github/pulls`);
  await page.getByText("Sample pull request: add a dark theme").first().click();
  await page.waitForURL(/[?&]preview=/, { timeout: 10000 });
  const phonePreview = page.getByRole("complementary", { name: "Preview" });
  await phonePreview.getByRole("textbox", { name: "Add a comment" }).fill("Seen on a phone");
  await phonePreview.getByRole("button", { name: /^Comment/ }).click();
  await phone.bodyHas("Seen on a phone", 10000);
  check("on a phone a pull request previews and takes a comment", true);
  if (await overflows(page)) wide.push("preview");
  await phone.shot("preview");

  // Archive from the inbox, unarchive from the archived page, on a phone. The comment made the
  // agent work again: the server refuses to archive a task whose agent may still act.
  await settled(phoneWork, "review");
  await page.goto(`${base}/`);
  const phoneRow = page
    .locator("div")
    .filter({ has: page.getByRole("link", { name: "Tidy the phone notes" }) })
    .last();
  await phoneRow.getByRole("button", { name: "Archive" }).click();
  let phoneArchived = false;
  for (let i = 0; i < 40 && !phoneArchived; i++) {
    phoneArchived = (await api("GET", `/sessions/${phoneWork}`)).body.session.archived;
    if (!phoneArchived) await new Promise((r) => setTimeout(r, 250));
  }
  await page.goto(`${base}/archived`);
  await page
    .getByRole("table", { name: "Archived tasks" })
    .getByRole("row")
    .filter({ hasText: "Tidy the phone notes" })
    .getByRole("button", { name: "Unarchive" })
    .click();
  let phoneBack = false;
  for (let i = 0; i < 40 && !phoneBack; i++) {
    phoneBack = !(await api("GET", `/sessions/${phoneWork}`)).body.session.archived;
    if (!phoneBack) await new Promise((r) => setTimeout(r, 250));
  }
  check("on a phone a task is archived from the inbox and unarchived from its page", phoneArchived && phoneBack);
  if (await overflows(page)) wide.push("/archived");

  // Search from the bottom bar, on a phone.
  await sections.getByRole("link", { name: "Search" }).click();
  await page.getByRole("combobox", { name: /^Search/ }).fill("phone notes");
  await page.getByRole("listbox", { name: "Results" }).getByRole("option").first().waitFor({ timeout: 10000 });
  await page.getByRole("combobox", { name: /^Search/ }).press("Enter");
  await page.waitForURL(new RegExp(`/tasks/${phoneWork}`), { timeout: 10000 });
  check("on a phone search opens a task", true);

  // A setting saved on a phone.
  await page.goto(`${base}/settings/behaviour`);
  const phoneDefaults = page.getByRole("group", { name: "Default permissions" });
  await phoneDefaults.getByRole("button", { name: "Autonomous", exact: true }).click();
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await page.getByRole("status").filter({ hasText: /saved/i }).first().waitFor({ timeout: 10000 });
  check("on a phone a setting is saved", (await api("GET", "/settings")).body.default_permission_mode === "autonomous");
  if (await overflows(page)) wide.push("/settings/behaviour");
  check("no page scrolls sideways on a phone", wide.length === 0, wide.join(", "));
  check("the phone console is clean", phone.errors.length === 0, JSON.stringify(phone.errors).slice(0, 300));

  // ---- The home repo's pull (workspace spec, section 8): in dry run the status is made up, with no remote.
  // A repo whose clone knows two branches of `origin`, and has neither checked out.
  const rebased = await repo("base-svc", { "README.md": "# base\n" });
  const baseGit = (...args) => execFileSync("git", ["-C", rebased.path, ...args], { encoding: "utf8" }).trim();
  baseGit("remote", "add", "origin", "https://example.invalid/base-svc.git");
  baseGit("update-ref", "refs/remotes/origin/main", "HEAD");
  baseGit("checkout", "-q", "-b", "feature");
  const nextTip = baseGit("commit-tree", "HEAD^{tree}", "-p", "HEAD", "-m", "next");
  baseGit("update-ref", "refs/remotes/origin/next", nextTip);
  baseGit("remote", "set-head", "origin", "main");
  const homeRepo = await repo("home", {
    "README.md": "# home\n",
    ".calin/workflows/verbose.yaml": `
version: 1
name: Verbose
nodes:
  - { id: start, type: start }
  - { id: tests, type: check, command: "yes x | head -10000; echo failed >&2; exit 7" }
  - { id: fix, type: agent, prompt: "Investigate {{nodes.tests.output}}" }
  - { id: end, type: end }
edges:
  - { from: start, to: tests }
  - { from: tests.fail, to: fix }
  - { from: fix.done, to: end }
`,
  }, { under: "homes" });
  const savedHome = await api("PUT", "/settings", { ...(await api("GET", "/settings")).body, home_repo: homeRepo.path });
  check("a home repo is saved for the pull", savedHome.status === 200, JSON.stringify(savedHome.body).slice(0, 200));
  const homePull = await open(DESKTOP, "home-pull");
  current = homePull;
  const verbose = await startTask("Run the verbose check", [], "autonomous", "verbose");
  check("the failed check reached its recovery step", (await settled(verbose, "review", "failed")) === "review");
  const checkLead = (await api("GET", `/sessions/${verbose}`)).body.agents[0].id;
  await homePull.page.goto(`${base}/tasks/${verbose}?agent=${checkLead}`);
  await homePull.bodyHas("Investigate [Partial check output, exit status 7", 15000);
  check("the mock lead received the partial output warning", (await homePull.page.locator("body").innerText()).includes("cannot prove absence"));
  await homePull.page.goto(`${base}/settings/projects`);
  const whereLooks = homePull.page.getByRole("region", { name: "Where Calin looks" });
  await whereLooks.getByText(/Last pull:/).waitFor({ timeout: 15000 });
  const pullText = await whereLooks.innerText();
  check("Settings shows the home repo's last pull and its short hash", /Last pull: .*· dry-run/.test(pullText), pullText.replace(/\s+/g, " ").slice(0, 200));
  check("Settings shows the next pull", /Next pull: in \d+ min/.test(pullText));
  await homePull.shot("home-pull");
  await whereLooks.getByRole("button", { name: "Pull now" }).click();
  await whereLooks.getByRole("button", { name: "Pull now" }).waitFor({ timeout: 10000 });
  check("Pull now answers and the button is back", (await api("GET", "/home/pull")).body.outcome.kind === "up_to_date");
  await whereLooks.getByRole("checkbox", { name: "Pull the home repo automatically" }).uncheck();
  await homePull.page.getByRole("button", { name: "Save", exact: true }).click();
  await homePull.page.getByRole("status").filter({ hasText: /saved/i }).first().waitFor({ timeout: 10000 });
  check("the automatic pull can be switched off and the status follows", (await api("GET", "/settings")).body.home_pull === false && (await api("GET", "/home/pull")).body.enabled === false);
  await whereLooks.getByRole("checkbox", { name: "Pull the home repo automatically" }).check();
  await homePull.page.getByRole("button", { name: "Save", exact: true }).click();
  await homePull.page.getByRole("status").filter({ hasText: /saved/i }).first().waitFor({ timeout: 10000 });
  check("the home repo's pull page is clean", homePull.errors.length === 0, JSON.stringify(homePull.errors).slice(0, 300));

  // ---- A repo's default branch (workspace spec, section 6), of a repo no repos.yaml declares.
  const editBase = (on) => on.getByRole("button", { name: "Edit base-svc" });
  const branchPicker = (on, which) => on.getByRole("combobox", { name: `${which} of base-svc` });
  const branchesRead = (on) => branchPicker(on, "Default branch").locator("option", { hasText: "next" }).waitFor({ state: "attached", timeout: 10000 });
  const saveRepo = (on) => on.getByRole("button", { name: "Save repo" });
  await homePull.page.reload();
  await editBase(homePull.page).click();
  await branchesRead(homePull.page);
  check("the repo editor starts on the default branch the repo has", (await branchPicker(homePull.page, "Default branch").inputValue()) === "main");
  check("a repo not in repos.yaml has its default branch only", (await branchPicker(homePull.page, "Production").count()) === 0);
  await branchPicker(homePull.page, "Default branch").selectOption("next");
  await saveRepo(homePull.page).scrollIntoViewIfNeeded();
  await homePull.shot("repo-default");
  await saveRepo(homePull.page).click();
  await homePull.page.getByRole("status").filter({ hasText: "The default branch of base-svc is next." }).waitFor({ timeout: 10000 });
  const baseTask = await startTask("Work from the new base", [rebased]);
  await settled(baseTask, "review");
  const startedAt = (await api("GET", `/sessions/${baseTask}`)).body.repos[0].base_ref;
  check("a new task starts from the default branch, not from what the clone has checked out", startedAt === nextTip, `${startedAt}, expected ${nextTip}`);
  const pullPhone = await open(PHONE, "home-pull-phone");
  current = pullPhone;
  await pullPhone.page.goto(`${base}/settings/projects`);
  await pullPhone.page.getByRole("button", { name: "Pull now" }).waitFor({ timeout: 15000 });
  await pullPhone.shot("home-pull");
  check("the pull status does not scroll sideways on a phone", !(await overflows(pullPhone.page)));
  await editBase(pullPhone.page).click();
  await branchesRead(pullPhone.page);
  await pullPhone.page.getByRole("button", { name: "Refresh from GitHub" }).click();
  await pullPhone.page.getByRole("status").filter({ hasText: "The default branch of base-svc is" }).waitFor({ timeout: 10000 });

  // ---- The same repo once repos.yaml declares it: branches and commands in one save.
  const reposFile = join(homeRepo.path, ".calin/repos.yaml");
  writeFileSync(reposFile, "# My repos.\nrepos:\n  base-svc:\n    setup: \"true\" # kept short\n");
  check("the home repo is read again", (await api("POST", "/repos/refresh")).status === 200);
  await homePull.page.setViewportSize({ width: 1280, height: 900 });
  await homePull.page.reload();
  current = homePull;
  await editBase(homePull.page).click();
  await branchesRead(homePull.page);
  check("a declared repo starts with its default branch not set", (await branchPicker(homePull.page, "Default branch").inputValue()) === "");
  check("the refresh is offered while the default branch is not declared", (await homePull.page.getByRole("button", { name: "Refresh from GitHub" }).count()) === 1);
  await branchPicker(homePull.page, "Default branch").selectOption("main");
  await branchPicker(homePull.page, "Test environment").selectOption("next");
  await branchPicker(homePull.page, "Production").selectOption("main");
  await homePull.page.getByRole("textbox", { name: "Clean of base-svc" }).fill("rm -rf dist");
  await saveRepo(homePull.page).scrollIntoViewIfNeeded();
  await homePull.shot("repo-editor");
  await saveRepo(homePull.page).click();
  await branchPicker(homePull.page, "Production").waitFor({ state: "detached", timeout: 10000 });
  const written = readFileSync(reposFile, "utf8");
  check("one save writes the branches and the commands to repos.yaml", ["# My repos.", "default_branch: main", "dev_branch: next", "prod_branch: main", 'clean: "rm -rf dist"'].every((part) => written.includes(part)), written);
  check("the declared default branch is the clone's", baseGit("symbolic-ref", "--short", "refs/remotes/origin/HEAD") === "origin/main");
  const tableRow = homePull.page.getByRole("table", { name: "Repos" }).getByRole("row").filter({ hasText: "base-svc" });
  check("the repos table shows the three branches", /main\s*test\s*next\s*prod\s*main/.test((await tableRow.innerText()).replace(/\s+/g, " ")), await tableRow.innerText());
  check("the repos table fits at 1280 px", !(await overflows(homePull.page)) && await homePull.page.getByRole("table", { name: "Repos" }).evaluate((table) => table.scrollWidth <= table.clientWidth + 1));
  await homePull.page.setViewportSize(DESKTOP);
  await editBase(homePull.page).click();
  await branchesRead(homePull.page);
  check("the refresh is gone once the default branch is declared", (await homePull.page.getByRole("button", { name: "Refresh from GitHub" }).count()) === 0);
  await homePull.page.getByRole("button", { name: "Cancel" }).click();
  current = pullPhone;
  await pullPhone.page.reload();
  await editBase(pullPhone.page).click();
  await branchesRead(pullPhone.page);
  await saveRepo(pullPhone.page).scrollIntoViewIfNeeded();
  await pullPhone.shot("repo-editor");
  check("the repo editor does not scroll sideways on a phone", !(await overflows(pullPhone.page)));
  const small = await pullPhone.page.getByRole("button", { name: /^(Save repo|Cancel|Edit base-svc)$/ }).or(pullPhone.page.getByRole("combobox", { name: / of base-svc$/ })).evaluateAll((all) => all.map((one) => one.getBoundingClientRect().height));
  check("its buttons and selects are touch targets on a phone", small.length === 6 && small.every((height) => height >= 44), String(small));
  check("the phone pull page is clean", pullPhone.errors.length === 0, JSON.stringify(pullPhone.errors).slice(0, 300));

  // ---- Scheduled tasks (integrations spec, section 3). The home pull's two pages are reused: the
  // server pairs at most 16 browsers and this run has them all.
  current = homePull;
  const sched = homePull.page;
  const schedTable = sched.getByRole("table", { name: "Scheduled tasks" });
  const taskChoices = (table, model, effort) => table.getByRole("cell", { name: `${model} · ${effort}`, exact: true });
  const schedForm = (name) => sched.getByRole("region", { name });
  const mockTool = (form) => form.getByRole("group", { name: "Tool", exact: true }).getByRole("button", { name: mock.id, exact: true });
  const firstModel = (form) => modelGroup(form).getByRole("button", { name: mock.models[0].label, exact: true });
  const taskEffort = (form, level) => form.getByRole("group", { name: "Effort", exact: true }).getByRole("button", { name: level, exact: true });
  await sched.goto(`${base}/settings/scheduled`);
  await sched.getByRole("button", { name: "+ New scheduled task" }).click();
  const newForm = schedForm("New scheduled task");
  await newForm.getByRole("textbox", { name: "Name of the scheduled task" }).fill("Weekday report");
  await newForm.getByRole("textbox", { name: "Prompt" }).fill("Summarise the day of {{date}}");
  check("a new scheduled task starts on every day at 02:00", (await newForm.getByRole("radio", { name: "Every day", checked: true }).count()) === 1 && (await newForm.getByLabel("Cron expression").innerText()) === "0 2 * * *");
  await newForm.getByRole("radio", { name: "Weekdays" }).click();
  await newForm.getByRole("textbox", { name: "Hour" }).fill("8");
  await newForm.getByRole("textbox", { name: "Minute" }).fill("0");
  check("the Weekdays choice makes the cron expression", (await newForm.getByLabel("Cron expression").innerText()) === "0 8 * * 1-5");
  await newForm.locator("ol li").nth(4).waitFor({ timeout: 10000 });
  check("the form lists the next five runs", (await newForm.locator("ol li").count()) === 5);
  await newForm.getByRole("radio", { name: "Custom" }).click();
  await newForm.getByRole("textbox", { name: "Schedule as a cron expression" }).fill("0 99 * * *");
  await newForm.getByRole("alert").waitFor({ timeout: 10000 });
  check("a schedule the server refuses shows why and cannot be created", (await newForm.getByRole("button", { name: "Create" }).isDisabled()) && /hour/.test(await newForm.getByRole("alert").first().innerText()));
  await newForm.getByRole("radio", { name: "Weekdays" }).click();
  await newForm.getByRole("textbox", { name: "Hour" }).fill("8");
  await mockTool(newForm).click();
  await firstModel(newForm).click();
  await taskEffort(newForm, "medium").click();
  // Nobody is there to answer in a session started by itself.
  await newForm.getByRole("button", { name: "Autonomous" }).click();
  await newForm.locator("ol li").nth(4).waitFor({ timeout: 10000 });
  await sched.screenshot({ path: join(shots, "desk-scheduled-form.png") });
  await newForm.getByRole("button", { name: "Create" }).click();
  await schedTable.getByText("Weekday report").waitFor({ timeout: 10000 });
  check("the new task's row says its trigger in words", /Every weekday at \d\d:\d\d/.test(await schedTable.innerText()), (await schedTable.innerText()).replace(/\s+/g, " ").slice(0, 200));
  const made = (await api("GET", "/automations")).body.find((one) => one.name === "Weekday report");
  check("the new scheduled task saves its tool and model", made?.session.runner === mock.id && made.session.model === mock.models[0].id);
  check("the new scheduled task saves its effort", made?.session.effort === "medium");
  check("the task is saved with its cron expression and both options off", made?.trigger.cron.endsWith(" * * 1-5") && made.auto_archive === false && made.once === false, JSON.stringify(made?.trigger));

  await sched.getByRole("button", { name: "Edit Weekday report" }).click();
  const editForm = schedForm("Edit scheduled task");
  check("editing shows the saved tool and model", (await mockTool(editForm).getAttribute("aria-pressed")) === "true" && (await firstModel(editForm).getAttribute("aria-pressed")) === "true");
  await secondModel(editForm).click();
  check("changing model keeps the saved effort", await taskEffort(editForm, "medium").getAttribute("aria-pressed") === "true");
  await taskEffort(editForm, "high").click();
  check("editing opens the form filled from the task, as the only form", (await editForm.getByRole("radio", { name: "Weekdays", checked: true }).count()) === 1 && (await editForm.getByRole("textbox", { name: "Name of the scheduled task" }).inputValue()) === "Weekday report" && (await sched.getByRole("region", { name: "New scheduled task" }).count()) === 0);
  await editForm.getByRole("checkbox", { name: "Archive its tasks when they finish" }).check();
  await editForm.locator("ol li").nth(4).waitFor({ timeout: 10000 });
  await editForm.getByRole("button", { name: "Save", exact: true }).click();
  await schedTable.getByRole("img", { name: "Its tasks are archived when they finish" }).waitFor({ timeout: 10000 });
  check("an auto-archive task shows the archive icon", true);
  check("the row shows the edited model and effort together", await taskChoices(schedTable, second.id, "high").isVisible());
  await sched.screenshot({ path: join(shots, "desk-scheduled-row.png") });
  check("the edit is saved over the same task", (await api("GET", `/automations/${made.id}`)).body.auto_archive === true && (await api("GET", "/automations")).body.filter((one) => one.name === "Weekday report").length === 1);

  await sched.getByRole("button", { name: "Run Weekday report now" }).click();
  let ran;
  for (let i = 0; i < 80 && ran === undefined; i++) {
    ran = (await api("GET", `/automations/${made.id}/runs`)).body[0]?.session_id ?? undefined;
    if (ran === undefined) await new Promise((r) => setTimeout(r, 250));
  }
  check("Run now starts a session of the task", ran !== undefined);
  check("its session finishes its work", ["review", "done"].includes(await settled(ran, "review", "done")));
  const scheduledLead = (await api("GET", `/sessions/${ran}`)).body.agents[0];
  check("Run now uses the edited model on the chosen tool", scheduledLead?.runner === mock.id && scheduledLead.model === second.id, JSON.stringify([scheduledLead?.runner, scheduledLead?.model]));
  check("Run now uses the edited effort", scheduledLead?.effort === "high", scheduledLead?.effort);
  let autoArchived = false;
  for (let i = 0; i < 80 && !autoArchived; i++) {
    autoArchived = (await api("GET", `/sessions/${ran}`)).body.session.archived === true;
    if (!autoArchived) await new Promise((r) => setTimeout(r, 250));
  }
  check("a session of an auto-archive task is archived by the server once it finishes", autoArchived);

  const toggle = sched.getByRole("switch", { name: "Switch Weekday report off" });
  await toggle.click();
  await sched.getByRole("switch", { name: "Switch Weekday report on" }).waitFor({ timeout: 10000 });
  check("the switch turns the task off", (await api("GET", `/automations/${made.id}`)).body.enabled === false);
  await sched.getByRole("button", { name: "Delete Weekday report" }).click();
  await sched.getByRole("dialog").getByRole("button", { name: "Delete the scheduled task" }).click();
  await schedTable.getByText("Weekday report").waitFor({ state: "detached", timeout: 10000 });
  check("the scheduled task page is clean", homePull.errors.length === 0, JSON.stringify(homePull.errors).slice(0, 300));

  current = pullPhone;
  const schedPhone = pullPhone.page;
  const longModel = "provider/team/scheduled-task-model-long-name-2026-12-27";
  await schedPhone.route("**/api/v1/runners", (route) => route.fulfill({
    json: [{ ...mock, models: [...mock.models, { ...second, id: longModel, label: longModel }] }],
  }), { times: 1 });
  await schedPhone.goto(`${base}/settings/scheduled`);
  await schedPhone.getByRole("button", { name: "+ New scheduled task" }).click();
  const phoneForm = schedPhone.getByRole("region", { name: "New scheduled task" });
  await phoneForm.getByRole("radio", { name: "Weekly" }).click();
  await phoneForm.getByRole("textbox", { name: "Hour" }).waitFor({ timeout: 10000 });
  await phoneForm.locator("ol li").nth(4).waitFor({ timeout: 10000 });
  await mockTool(phoneForm).click();
  await secondModel(phoneForm).click();
  const longChoice = modelGroup(phoneForm).getByRole("button", { name: longModel });
  const phoneEffort = taskEffort(phoneForm, "xhigh");
  await phoneEffort.click();
  const scheduledChoices = await Promise.all([mockTool(phoneForm).boundingBox(), secondModel(phoneForm).boundingBox(), longChoice.boundingBox(), phoneEffort.boundingBox()]);
  check("the scheduled tool, model and effort fit on a phone and have 44 px targets", scheduledChoices.every((box) => box?.height >= 44 && box.width >= 44 && box.x >= 0 && box.x + box.width <= PHONE.width), JSON.stringify(scheduledChoices));
  await schedPhone.screenshot({ path: join(shots, "phone-scheduled-form.png") });
  const phoneRadio = await phoneForm.getByRole("radio", { name: "Weekdays" }).boundingBox();
  check("the scheduled task form does not scroll sideways on a phone and its choices are 44 px", !(await overflows(schedPhone)) && phoneRadio.height >= 44, JSON.stringify(phoneRadio));
  await longChoice.click();
  await phoneForm.getByRole("textbox", { name: "Name of the scheduled task" }).fill("Weekly review");
  await phoneForm.getByRole("textbox", { name: "Prompt" }).fill("Review the week");
  await phoneForm.getByRole("button", { name: "Create" }).click();
  const phoneTable = schedPhone.getByRole("table", { name: "Scheduled tasks" });
  await taskChoices(phoneTable, longModel, "xhigh").waitFor({ timeout: 10000 });
  check("the long model and effort fit in the phone row", await phoneTable.evaluate((table) => table.scrollWidth <= table.clientWidth));
  await schedPhone.screenshot({ path: join(shots, "phone-scheduled-row.png") });
  check("the phone scheduled task page is clean", pullPhone.errors.length === 0, JSON.stringify(pullPhone.errors).slice(0, 300));

  // ---- The home terminal (workspace spec, section 9): a shell in the home repo, from any screen,
  // that is still the same shell after leaving the page. The home repo was saved above.
  // The pull's two pages are reused: the server pairs at most 16 browsers and this run has them all.
  const homeShell = homePull;
  current = homeShell;
  const hs = homeShell.page;
  const onScreen = (text) =>
    hs.waitForFunction((needle) => document.querySelector(".xterm")?.textContent.includes(needle), text, { timeout: 15000 }).then(() => true, () => false);
  await hs.goto(`${base}/settings/doctor`);
  await hs.locator("footer").getByRole("link", { name: "Home terminal" }).waitFor({ timeout: 15000 });
  await hs.keyboard.press("Alt+KeyH");
  await hs.waitForURL(`${base}/terminal`, { timeout: 10000 });
  await hs.locator(".xterm").first().waitFor({ timeout: 15000 });
  await hs.waitForFunction(() => document.querySelector(".xterm-rows")?.textContent.trim(), null, { timeout: 15000 });
  await hs.locator(".xterm").first().click();
  await hs.keyboard.type("echo calin-$((6*7)) && pwd\n");
  check("ALT H opens a home terminal that runs a command", await onScreen("calin-42"));
  check("the home terminal starts in the home repo", await onScreen(homeRepo.path));
  await homeShell.shot("home-terminal");
  await hs.keyboard.type("echo newline-$((40+2))");
  await hs.keyboard.press("Control+KeyJ");
  check("Ctrl+J in the terminal is the shell's newline and does not open New task", (await onScreen("newline-42")) && hs.url() === `${base}/terminal`);
  await hs.keyboard.press("Meta+KeyJ");
  await hs.waitForURL(`${base}/new`, { timeout: 10000 });
  check("⌘J in the terminal opens New task", true);
  await hs.locator("footer").getByRole("link", { name: "Settings" }).click();
  await hs.waitForURL(`${base}/settings/behaviour`, { timeout: 10000 });
  await hs.locator("footer").getByRole("link", { name: "Home terminal" }).click();
  await hs.waitForURL(`${base}/terminal`, { timeout: 10000 });
  check("coming back to the home terminal shows the same shell and its output", await onScreen("calin-42"));
  check("the home terminal page is clean", homeShell.errors.length === 0, JSON.stringify(homeShell.errors).slice(0, 300));
  const homePhone = pullPhone;
  current = homePhone;
  await homePhone.page.goto(`${base}/`);
  await homePhone.page.getByRole("link", { name: "Home terminal" }).click();
  await homePhone.page.waitForURL(`${base}/terminal`, { timeout: 10000 });
  await homePhone.page.waitForFunction(() => document.querySelector(".xterm-rows")?.textContent.trim(), null, { timeout: 15000 });
  await homePhone.shot("home-terminal");
  check("the home terminal opens from the phone and does not scroll sideways", !(await overflows(homePhone.page)));
  check("the phone home terminal page is clean", homePhone.errors.length === 0, JSON.stringify(homePhone.errors).slice(0, 300));

  // ---- Google Cloud sign-in: the status bar button (desk) and the home screen's (phone) start `gcloud
  // auth login` on the server; this browser is on localhost, so it runs in local mode.
  const gcloudSignIn = async (view, label, name) => {
    await env.signOutGcloud();
    current = view;
    const { page } = view;
    const project = Promise.withResolvers();
    await page.route("**/api/v1/project", async (route) => {
      await project.promise;
      await route.continue();
    });
    await page.goto(`${base}/settings/doctor`);
    await page.getByText("gcloud auth login", { exact: true }).waitFor({ timeout: 15000 });
    const checking = page.getByText("Checking…", { exact: true });
    check(`${label}: Doctor shows Checking… while it waits for the GitHub project`, await checking.isVisible());
    project.resolve();
    await checking.waitFor({ state: "hidden", timeout: 15000 });
    await page.unroute("**/api/v1/project");
    check(
      `${label}: Doctor warns that gcloud is not signed in, with the command and a Sign in button`,
      (await page.getByRole("button", { name: "Sign in", exact: true }).count()) === 1,
    );
    if (label === "desk") await page.screenshot({ path: join(shots, "desk-doctor-gcloud.png") });
    if (label === "phone") await page.goto(`${base}/`);
    const button = page.locator('[data-part="gcloud"] button');
    await button.waitFor({ timeout: 15000 });
    check(`${label}: the Google Cloud button says to sign in, with a warning dot`, (await button.getAttribute("aria-label")) === "Sign in to Google Cloud" && (await page.locator('[data-part="gcloud-warning"]').count()) === 1);
    if (label === "phone") {
      check("phone: the Google Cloud button is at least 44 px and the page does not scroll sideways", (await button.boundingBox()).height >= 44 && !(await overflows(page)));
    } else {
      check("desk: the Google Cloud button is in the left group of the status bar", (await page.locator('footer > div:first-child [data-part="gcloud"]').count()) === 1);
    }
    await button.click();
    const toast = page.locator('[data-part="toasts"] [role="status"]').filter({ hasText: "Signed in to Google Cloud as dev@example.com" });
    await toast.waitFor({ timeout: 20000 });
    check(`${label}: signing in shows the account in a notice`, true);
    check(`${label}: the button now says who is signed in, with no warning dot`, (await button.getAttribute("aria-label")) === "Google Cloud: signed in as dev@example.com" && (await page.locator('[data-part="gcloud-warning"]').count()) === 0);
    await page.screenshot({ path: join(shots, `${label}-${name}.png`) });
    await page.goto(`${base}/settings/doctor`);
    await page.getByText("Signed in as dev@example.com.").waitFor({ timeout: 15000 });
    check(`${label}: Doctor shows Google Cloud signed in`, (await page.getByRole("button", { name: "Sign in", exact: true }).count()) === 0);
    check(`${label}: the Google Cloud pages are clean`, view.errors.length === 0, JSON.stringify(view.errors).slice(0, 300));
  };
  // The pull's two pages again: the server pairs at most 16 browsers and this run has them all.
  await gcloudSignIn(homePull, "desk", "gcloud");
  await gcloudSignIn(pullPhone, "phone", "gcloud");

  const capacityId = await startTask("Check the queue. demo: overload");
  const capacityState = await settled(capacityId, "review", "failed", "waiting");
  const recovered = (await api("GET", `/sessions/${capacityId}`)).body.session;
  check(
    "an overloaded model yields the turn to the other model in the same session",
    capacityState === "review" && recovered.model === second.id,
    JSON.stringify([capacityState, recovered.model]),
  );
  for (const view of [homePull, pullPhone]) {
    current = view;
    await view.page.goto(`${base}/tasks/${capacityId}`);
    await leadChat(view.page);
    const conversation = view.page.locator("main");
    await conversation.getByText(/mock-1.*overloaded/i).first().waitFor({ timeout: 15000 });
    await conversation.getByText(/Continuing on .*mock-2/i).first().waitFor({ timeout: 15000 });
    check(`overload recovery is visible at ${view.page.viewportSize().width} px`, !(await overflows(view.page)));
    await view.shot("overload");
  }

  env.results.push(...await idleHandoff(binary, shots));
  failed = env.results.some((result) => !result.ok);
} catch (error) {
  console.log(`FAIL  the run broke: ${error.message.split("\n")[0]}`);
  console.log(error.stack?.split("\n").slice(1, 4).join("\n"));
  if (current?.errors.length) console.log(`      console: ${JSON.stringify(current.errors).slice(0, 600)}`);
  await current?.shot("failure").catch(() => {});
  failed = true;
} finally {
  await env.close();
}

console.log(failed ? "\nE2E FAILED" : `\nE2E PASSED (${env.results.length} checks)`);
process.exit(failed ? 1 : 0);
