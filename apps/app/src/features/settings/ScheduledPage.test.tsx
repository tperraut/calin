import type { Api } from "@calin/client/api/http";
import type { CronPreview } from "@calin/client/gen/CronPreview";
import type { Effort } from "@calin/client/gen/Effort";
import { makeHealth, makeRepo, makeRunner } from "@calin/client/testing/fixtures";
import { makeAutomation } from "@calin/client/testing/integrations";
import { flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../../test/app";
import { find, settle } from "../../test/render";
import { chooseSortBy, expectSortCycle } from "../../test/sorting";

const NEXT = [0, 1, 2, 3, 4].map((day) => Date.now() + (day + 1) * 24 * 60 * 60 * 1000);
const GOOD: CronPreview = { text: "Every day at 02:00", next: NEXT, problem: null };
const BAD: CronPreview = { text: null, next: [], problem: "the hour field: 99 is too big" };

const previewCron = vi.fn((expr: string) => Promise.resolve(expr.includes("99") ? BAD : GOOD));

const server = (patch: Partial<Api> = {}): Partial<Api> => ({
  listRepos: () => Promise.resolve([makeRepo("api"), makeRepo("web")]),
  health: () => Promise.resolve(makeHealth({ dry_run: false })),
  listRunners: () =>
    Promise.resolve([
      makeRunner("claude", ["Sonnet 4", "Sonnet 5"], true),
      makeRunner("codex", ["gpt-6"]),
      makeRunner("mock"),
    ]),
  previewCron,
  ...patch,
});

const byLabel = <T extends HTMLElement = HTMLButtonElement>(host: ParentNode, label: string): T =>
  find<T>(host, `[aria-label="${label}"]`);
const radio = (host: ParentNode, name: string): HTMLButtonElement => {
  const found = [...host.querySelectorAll<HTMLButtonElement>('[role="radio"]')].find(
    (one) => one.textContent?.trim() === name,
  );
  if (found === undefined) throw new Error(`no radio ${name}`);
  return found;
};
const named = (host: ParentNode, name: string): HTMLButtonElement => {
  const found = [...host.querySelectorAll("button")].find(
    (one) => (one.getAttribute("aria-label") ?? one.textContent?.trim()) === name,
  );
  if (found === undefined) throw new Error(`no button ${name}`);
  return found;
};
const click = async (element: HTMLElement) => {
  element.click();
  flush();
  await settle();
};
const type = async (input: HTMLInputElement | HTMLTextAreaElement, value: string) => {
  input.value = value;
  input.dispatchEvent(new Event("input", { bubbles: true }));
  flush();
  await settle();
};
const cron = (host: ParentNode) => byLabel(host, "Cron expression").textContent;
const nextRuns = (host: ParentNode) => host.querySelectorAll("ol li");

const nightly = makeAutomation("a1", { name: "Nightly deps" });

async function newTask() {
  const createAutomation = vi.fn(() => Promise.resolve(nightly));
  const { host } = await mountApp("/settings/scheduled", { api: server({ createAutomation }) });
  await until(() => host.textContent?.includes("New scheduled task") === true);
  await click(named(host, "+ New scheduled task"));
  await type(byLabel<HTMLInputElement>(host, "Name of the scheduled task"), "Nightly");
  await type(byLabel<HTMLTextAreaElement>(host, "Prompt"), "Update the dependencies");
  await until(() => nextRuns(host).length === 5);
  return { host, createAutomation };
}

describe("the scheduled tasks table", () => {
  it.each([
    ["desk", undefined],
    ["phone", PHONE],
  ])("shows and sorts the saved model and effort, including defaults (%s)", async (_, width) => {
    const levels: Effort[] = ["high", "xhigh", "low", "medium"];
    const list = [
      ...levels.map((effort) =>
        makeAutomation(effort, { session: { ...nightly.session, model: "gpt-6", effort } }),
      ),
      makeAutomation("effort", { session: { ...nightly.session, effort: "low" } }),
      nightly,
      makeAutomation("model", { session: { ...nightly.session, model: "gpt-6" } }),
    ];
    const { host } = await mountApp("/settings/scheduled", {
      width,
      api: server({ listAutomations: () => Promise.resolve(list) }),
    });
    await until(() => host.textContent?.includes("Nightly deps") === true);
    const choices = () =>
      [...byLabel(host, "Scheduled tasks").querySelectorAll('[role="rowgroup"] [role="row"]')].map(
        (row) => row.querySelectorAll('[role="cell"]')[1]?.textContent ?? "",
      );
    expect(choices()).toEqual([
      ...levels.map((effort) => `gpt-6 · ${effort}`),
      "Default · low",
      "Default · Default",
      "gpt-6 · Default",
    ]);
    const ascending = [
      "Default · Default",
      "Default · low",
      "gpt-6 · Default",
      "gpt-6 · low",
      "gpt-6 · medium",
      "gpt-6 · high",
      "gpt-6 · xhigh",
    ];
    if (width === PHONE) {
      await chooseSortBy(host, "Model & effort");
      expect(choices()).toEqual(ascending);
    } else {
      await expectSortCycle(host, "Model & effort", choices, ascending, [...ascending].reverse());
    }
  });
});

describe("the scheduled tasks' row actions", () => {
  it("switches a task off with its switch, and sends everything else as it was", async () => {
    const archiving = makeAutomation("a1", {
      name: "Nightly deps",
      auto_archive: true,
      once: true,
    });
    const putAutomation = vi.fn(() => Promise.resolve(archiving));
    const { host } = await mountApp("/settings/scheduled", {
      api: server({ listAutomations: () => Promise.resolve([archiving]), putAutomation }),
    });
    await until(() => host.textContent?.includes("Nightly deps") === true);
    const toggle = byLabel(host, "Switch Nightly deps off");
    expect(toggle.getAttribute("role")).toBe("switch");
    expect(toggle.getAttribute("aria-checked")).toBe("true");
    await click(toggle);
    expect(putAutomation).toHaveBeenCalledWith("a1", {
      name: "Nightly deps",
      enabled: false,
      trigger: archiving.trigger,
      session: archiving.session,
      auto_archive: true,
      once: true,
    });
  });

  it("offers to switch a task that is off on", async () => {
    const off = makeAutomation("a1", { name: "Nightly deps", enabled: false });
    const { host } = await mountApp("/settings/scheduled", {
      api: server({ listAutomations: () => Promise.resolve([off]) }),
    });
    await until(() => host.textContent?.includes("Nightly deps") === true);
    expect(byLabel(host, "Switch Nightly deps on").getAttribute("aria-checked")).toBe("false");
  });

  it("runs a task now with its play button", async () => {
    const runAutomation = vi.fn(() => Promise.resolve({}) as ReturnType<Api["runAutomation"]>);
    const { host } = await mountApp("/settings/scheduled", {
      api: server({ listAutomations: () => Promise.resolve([nightly]), runAutomation }),
    });
    await until(() => host.textContent?.includes("Nightly deps") === true);
    await click(byLabel(host, "Run Nightly deps now"));
    expect(runAutomation).toHaveBeenCalledWith("a1", {});
  });

  it("marks the tasks that archive their sessions, and the ones that run once", async () => {
    const archiving = makeAutomation("a2", { name: "Tidy", auto_archive: true, once: true });
    const { host } = await mountApp("/settings/scheduled", {
      api: server({ listAutomations: () => Promise.resolve([nightly, archiving]) }),
    });
    await until(() => host.textContent?.includes("Tidy") === true);
    const marks = host.querySelectorAll('[aria-label="Its tasks are archived when they finish"]');
    expect(marks).toHaveLength(1);
    expect(marks[0]?.closest("tr, [role='row']")?.textContent).toContain("Tidy");
    expect(host.textContent).toContain("Every weekday at 08:00 · once");
    expect(host.textContent?.match(/· once/g)).toHaveLength(1);
  });
});

describe("the scheduled task form", () => {
  it("uses the chosen tool, model and effort for a new task", async () => {
    const { host, createAutomation } = await newTask();
    const tools = byLabel(host, "Tool");
    expect(named(tools, "Default").getAttribute("aria-pressed")).toBe("true");
    expect(named(byLabel(host, "Model"), "Default").getAttribute("aria-pressed")).toBe("true");
    const effort = byLabel(host, "Effort");
    expect(named(effort, "Default").getAttribute("aria-pressed")).toBe("true");
    expect(tools.textContent).not.toContain("mock");
    await click(named(tools, "Claude Code"));
    expect(
      [...byLabel(host, "Model").querySelectorAll("button")].map((button) => button.textContent),
    ).toEqual(["Default", "Sonnet 5", "1 more"]);
    await click(named(host, "1 more"));
    await click(named(effort, "high"));
    await click(named(host, "Sonnet 4"));
    await click(named(tools, "Claude Code"));
    await click(named(host, "Create"));
    expect(createAutomation).toHaveBeenCalledWith(
      expect.objectContaining({
        session: expect.objectContaining({ runner: "claude", model: "Sonnet 4", effort: "high" }),
      }),
    );
  });

  it.each([
    ["Codex", "gpt-6", "codex", "gpt-6"],
    ["Codex", "Default", "codex", null],
    ["Default", "Default", null, null],
  ])("changes the saved tool to %s and model to %s", async (tool, choice, runner, model) => {
    const original = {
      ...nightly,
      session: { ...nightly.session, runner: "claude", model: "Sonnet 5", effort: "medium" },
    } satisfies typeof nightly;
    const putAutomation = vi.fn(() => Promise.resolve(original));
    const { host } = await mountApp("/settings/scheduled", {
      api: server({ listAutomations: () => Promise.resolve([original]), putAutomation }),
    });
    await until(() => host.textContent?.includes("Nightly deps") === true);
    await click(byLabel(host, "Edit Nightly deps"));
    expect(named(host, "Sonnet 5").getAttribute("aria-pressed")).toBe("true");
    await click(named(byLabel(host, "Tool"), tool));
    expect(named(byLabel(host, "Effort"), "Default").getAttribute("aria-pressed")).toBe("true");
    const models = byLabel(host, "Model");
    expect(models.textContent).not.toContain("Sonnet");
    expect(named(models, "Default").getAttribute("aria-pressed")).toBe("true");
    if (choice !== "Default") await click(named(models, choice));
    await until(() => nextRuns(host).length === 5);
    await click(named(host, "Save"));
    expect(putAutomation).toHaveBeenCalledWith(
      "a1",
      expect.objectContaining({ session: { ...nightly.session, runner, model } }),
    );
  });

  it.each([
    ["desk", undefined],
    ["phone", PHONE],
  ])("builds the cron of each choice (%s)", async (_, width) => {
    const { host } = await mountApp("/settings/scheduled", { width, api: server() });
    await until(() => host.textContent?.includes("New scheduled task") === true);
    await click(named(host, "+ New scheduled task"));
    expect(radio(host, "Every day").getAttribute("aria-checked")).toBe("true");
    expect(host.querySelector('[role="radiogroup"]')).not.toBeNull();
    expect(cron(host)).toBe("0 2 * * *");

    await click(radio(host, "Weekdays"));
    expect(cron(host)).toBe("0 2 * * 1-5");

    await type(byLabel<HTMLInputElement>(host, "Hour"), "8");
    await type(byLabel<HTMLInputElement>(host, "Minute"), "30");
    expect(cron(host)).toBe("30 8 * * 1-5");
    expect(host.textContent).toContain("server time");

    await click(radio(host, "Weekly"));
    expect(cron(host)).toBe("30 8 * * 1");
    await click(named(host, "Wed"));
    await click(named(host, "Sun"));
    expect(cron(host)).toBe("30 8 * * 0,1,3");
    await click(named(host, "Mon"));
    await click(named(host, "Wed"));
    await click(named(host, "Sun"));
    // The last day stays.
    expect(cron(host)).toBe("30 8 * * 0");

    await click(radio(host, "Every N hours"));
    expect(cron(host)).toBe("30 */6 * * *");
    await type(byLabel<HTMLInputElement>(host, "Hours between runs"), "4");
    expect(cron(host)).toBe("30 */4 * * *");

    await click(radio(host, "Custom"));
    expect(byLabel<HTMLInputElement>(host, "Schedule as a cron expression").value).toBe(
      "30 */4 * * *",
    );
    await type(byLabel<HTMLInputElement>(host, "Schedule as a cron expression"), "0 0 1 * *");
    expect(cron(host)).toBe("0 0 1 * *");
  });

  it("shows the next five runs, or the server's reason, and creates only a valid schedule", async () => {
    const { host, createAutomation } = await newTask();
    expect(host.textContent).toContain("Next 5 runs");
    expect(nextRuns(host)[0]?.textContent).toMatch(/^\w{3} \d\d:\d\d in \d+ (h|d)$/);
    expect(named(host, "Create").disabled).toBe(false);

    await click(radio(host, "Custom"));
    await type(byLabel<HTMLInputElement>(host, "Schedule as a cron expression"), "0 99 * * *");
    await until(() => host.textContent?.includes("the hour field: 99 is too big") === true);
    expect(nextRuns(host)).toHaveLength(0);
    expect(named(host, "Create").disabled).toBe(true);

    await type(byLabel<HTMLInputElement>(host, "Schedule as a cron expression"), "0 3 * * *");
    await until(() => nextRuns(host).length === 5);
    await click(named(host, "Create"));
    expect(createAutomation).toHaveBeenCalledWith({
      name: "Nightly",
      enabled: true,
      trigger: { kind: "schedule", cron: "0 3 * * *" },
      session: {
        prompt: "Update the dependencies",
        workflow: null,
        repos: [],
        runner: null,
        model: null,
        permission_mode: "accept_edits",
      },
      auto_archive: false,
      once: false,
    });
    expect(host.querySelector('section[aria-label="New scheduled task"]')).toBeNull();
  });

  it("opens an edit on the task's own values, keeps what the form does not show, and saves through update", async () => {
    const original = makeAutomation("a1", {
      name: "Nightly deps",
      enabled: false,
      once: true,
      trigger: { kind: "schedule", cron: "30 8 * * 1-5" },
      session: {
        prompt: "Update {{date}}",
        workflow: "quick",
        repos: [{ repo_id: "web", mode: "read" }],
        runner: "claude",
        model: "opus",
        effort: "xhigh",
        permission_mode: "autonomous",
      },
    });
    const putAutomation = vi.fn(() => Promise.resolve(original));
    const createAutomation = vi.fn();
    const { host } = await mountApp("/settings/scheduled", {
      api: server({
        listAutomations: () => Promise.resolve([original]),
        putAutomation,
        createAutomation,
      }),
    });
    await until(() => host.textContent?.includes("Nightly deps") === true);
    await click(named(host, "+ New scheduled task"));
    expect(host.querySelectorAll('section[aria-label$="scheduled task"]')).toHaveLength(1);
    await click(byLabel(host, "Edit Nightly deps"));
    // One form at a time: the new-task form made way for the edit.
    expect(host.querySelectorAll('section[aria-label$="scheduled task"]')).toHaveLength(1);
    expect(host.querySelector('section[aria-label="Edit scheduled task"]')).not.toBeNull();
    expect(byLabel<HTMLInputElement>(host, "Name of the scheduled task").value).toBe(
      "Nightly deps",
    );
    expect(radio(host, "Weekdays").getAttribute("aria-checked")).toBe("true");
    expect(byLabel<HTMLInputElement>(host, "Hour").value).toBe("8");
    expect(byLabel<HTMLInputElement>(host, "Minute").value).toBe("30");
    expect(byLabel<HTMLTextAreaElement>(host, "Prompt").value).toBe("Update {{date}}");
    expect(named(host, "web").getAttribute("aria-pressed")).toBe("true");
    expect(named(host, "api").getAttribute("aria-pressed")).toBe("false");
    expect(named(host, "Claude Code").getAttribute("aria-pressed")).toBe("true");
    expect(named(host, "opus").getAttribute("aria-pressed")).toBe("true");
    expect(named(byLabel(host, "Effort"), "xhigh").getAttribute("aria-pressed")).toBe("true");
    expect(named(host, "Autonomous").getAttribute("aria-pressed")).toBe("true");
    const [archive, once] = [...host.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')];
    expect(archive?.checked).toBe(false);
    expect(once?.checked).toBe(true);

    await type(byLabel<HTMLInputElement>(host, "Name of the scheduled task"), "Nightly");
    await click(radio(host, "Every day"));
    await click(archive as HTMLInputElement);
    await until(() => nextRuns(host).length === 5);
    await click(named(host, "Save"));
    expect(createAutomation).not.toHaveBeenCalled();
    expect(putAutomation).toHaveBeenCalledWith("a1", {
      name: "Nightly",
      enabled: false,
      trigger: { kind: "schedule", cron: "30 8 * * *" },
      session: original.session,
      auto_archive: true,
      once: true,
    });
    expect(host.querySelector('section[aria-label="Edit scheduled task"]')).toBeNull();
  });
});
