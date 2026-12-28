import { claude, claudeFolded, claudeShown } from "../../test/runners";
import type { Api } from "@calin/client/api/http";
import { HttpError } from "@calin/client/api/http";
import type { IssueDetail } from "@calin/client/gen/IssueDetail";
import {
  makeDetail,
  makeRepo,
  makeRunner,
  makeSession,
  makeSettings,
  makeHealth,
} from "@calin/client/testing/fixtures";
import { clearStarted, justStarted } from "../flow/started";
import { flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, until } from "../../test/app";
import { find, settle, unmountAll } from "../../test/render";

const web = makeRepo("web", { remote_url: "git@github.com:acme/web.git" });
const issue: IssueDetail = {
  issue: {
    number: 85,
    title: "Search is slow",
    state: "open",
    labels: [],
    author: null,
    updated_at: 1,
    url: "https://github.com/acme/web/issues/85",
  },
  body: "",
  comments: [],
};
const LINK = "https://github.com/acme/web/issues/85";

const api = (patch: Partial<Api> = {}): Partial<Api> => ({
  listRepos: () => Promise.resolve([web]),
  listRunners: () =>
    Promise.resolve([
      makeRunner("claude", ["opus", "sonnet"], true),
      makeRunner("codex", ["gpt-6"]),
    ]),
  getSettings: () =>
    Promise.resolve(
      makeSettings({
        default_models: { claude: "opus" },
        default_efforts: { claude: "high" },
      }),
    ),
  getIssue: () => Promise.resolve(issue),
  ...patch,
});

const page = (host: HTMLElement) => find(host, "main");
const box = (host: HTMLElement) => find<HTMLTextAreaElement>(host, "textarea");
const start = (host: HTMLElement) =>
  [...host.querySelectorAll("button")].find(
    (button) => button.textContent === "Start task",
  ) as HTMLButtonElement;
const type = (element: HTMLTextAreaElement, text: string) => {
  element.value = text;
  element.dispatchEvent(new Event("input", { bubbles: true }));
  flush();
};
const choice = (host: HTMLElement, group: string, label: string) =>
  [...find(host, `[role="group"][aria-label="${group}"]`).querySelectorAll("button")].find(
    (button) => button.textContent === label,
  ) as HTMLButtonElement;

const tick = (host: HTMLElement, label: string) =>
  [...host.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')].find(
    (one) => one.closest("label")?.textContent?.trim() === label,
  )!;

describe("the new task page", () => {
  it("sends explicit task overrides, including off", async () => {
    const createSession = vi.fn(() => Promise.resolve(makeDetail(makeSession("new1", 1))));
    const { host } = await mountApp("/new", { api: api({ createSession }) });
    await until(() => tick(host, "Continue when usage is back") !== undefined);
    choice(host, "Idle conversations", "Ask every time").click();
    flush();
    choice(host, "Recoverable check output", "Off").click();
    flush();
    type(box(host), "Fix the build");
    start(host).click();
    await settle();
    expect(createSession).toHaveBeenCalledWith(
      expect.objectContaining({
        task_preferences: { idle_handoff: "ask", check_output: false },
      }),
    );
  });

  it("has one box, no repo picker and a Start button that is off while the box is empty", async () => {
    const { host } = await mountApp("/new", { api: api() });
    expect(host.querySelectorAll("textarea")).toHaveLength(1);
    expect(page(host).textContent).not.toContain("Kind of work");
    expect(start(host).disabled).toBe(true);
    type(box(host), "Fix the build");
    expect(start(host).disabled).toBe(false);
    type(box(host), "   ");
    expect(start(host).disabled).toBe(true);
  });

  it("fills the box from ?text= and starts nothing by itself", async () => {
    const createSession = vi.fn();
    const { host } = await mountApp(`/new?text=${encodeURIComponent("Fix the build\n")}`, {
      api: api({ createSession }),
    });
    expect(box(host).value).toBe("Fix the build\n");
    await settle();
    expect(createSession).not.toHaveBeenCalled();
  });

  it("keeps the text when the user leaves and comes back, and clears it once the task starts", async () => {
    const first = await mountApp("/new", { api: api() });
    type(box(first.host), "Fix the build");
    unmountAll();

    const createSession = vi.fn(() => Promise.resolve(makeDetail(makeSession("s9", 1))));
    const back = await mountApp("/new", { api: api({ createSession }) });
    expect(box(back.host).value).toBe("Fix the build");
    await until(() => !start(back.host).disabled);
    start(back.host).click();
    await until(() => createSession.mock.calls.length === 1);
    expect(back.data.ui.draft("new")).toBe("");
    unmountAll();

    const later = await mountApp("/new", { api: api() });
    expect(box(later.host).value).toBe("");
  });

  describe("coming back to a task that was not started", () => {
    const pressed = (host: HTMLElement, group: string) =>
      find(host, `[role="group"][aria-label="${group}"] [aria-pressed="true"]`).textContent;
    const pick = (host: HTMLElement, group: string, label: string) => {
      choice(host, group, label).click();
      flush();
    };
    const role = (name: string) => ({ name, instructions: "", description: "", hint: "" });
    const roles = [role("planner"), role("coder")];
    const withRoles = (patch: Partial<Api> = {}) =>
      api({
        getSettings: () =>
          Promise.resolve(makeSettings({ default_models: { claude: "opus" }, roles })),
        ...patch,
      });
    const loaded = (host: HTMLElement) =>
      until(() => host.querySelector('[role="group"][aria-label="Role"]') !== null);
    const attach = (host: HTMLElement, name: string) => {
      const picker = find<HTMLInputElement>(host, 'input[type="file"]');
      Object.defineProperty(picker, "files", { value: [new File(["x"], name)] });
      picker.dispatchEvent(new Event("change", { bubbles: true }));
      flush();
    };
    const upload = (name: string) =>
      Promise.resolve({ id: `id-${name}`, name, content_type: "image/png", size: 2048 });
    const go = async (host: HTMLElement, path: string) => {
      find<HTMLAnchorElement>(host, `a[href="${path}"]`).click();
      await until(() => window.location.pathname === path);
    };

    it("brings every option back, starts with them, and then begins from the defaults", async () => {
      const first = await mountApp("/new", { api: withRoles() });
      await loaded(first.host);
      pick(first.host, "Role", "coder");
      pick(first.host, "Tool", "Codex");
      pick(first.host, "Model", "gpt-6");
      pick(first.host, "Effort", "xhigh");
      pick(first.host, "Permissions", "Ask");
      pick(first.host, "Idle conversations", "Observe");
      pick(first.host, "Recoverable check output", "Off");
      tick(first.host, "Continue when usage is back").click();
      tick(first.host, "Advisor for the main agent").click();
      type(box(first.host), "Fix the build");
      unmountAll();

      const createSession = vi.fn(() => Promise.resolve(makeDetail(makeSession("s9", 1))));
      const back = await mountApp("/new", { api: withRoles({ createSession }) });
      await loaded(back.host);
      expect(pressed(back.host, "Role")).toBe("coder");
      expect(pressed(back.host, "Tool")).toBe("Codex");
      expect(pressed(back.host, "Model")).toBe("gpt-6");
      expect(tick(back.host, "Advisor for the main agent").checked).toBe(true);
      start(back.host).click();
      await until(() => createSession.mock.calls.length === 1);
      expect(createSession).toHaveBeenCalledWith({
        prompt: "Fix the build",
        repos: [],
        role: "coder",
        runner: "codex",
        model: "gpt-6",
        effort: "xhigh",
        permission_mode: "ask",
        auto_resume: false,
        advisor: true,
        task_preferences: { idle_handoff: "observe", check_output: false },
      });
      await settle();
      unmountAll();

      const later = await mountApp("/new", { api: withRoles() });
      await loaded(later.host);
      expect(pressed(later.host, "Role")).toBe("planner");
      expect(pressed(later.host, "Tool")).toBe("Claude Code");
      expect(pressed(later.host, "Permissions")).toBe("Autonomous");
      expect(tick(later.host, "Continue when usage is back").checked).toBe(true);
      expect(tick(later.host, "Advisor for the main agent").checked).toBe(false);
    });

    it("lets an option the user left alone follow the settings", async () => {
      const first = await mountApp("/new", { api: withRoles() });
      await loaded(first.host);
      pick(first.host, "Permissions", "Ask");
      unmountAll();

      const getSettings = () =>
        Promise.resolve(makeSettings({ default_models: { claude: "sonnet" }, roles }));
      const back = await mountApp("/new", { api: withRoles({ getSettings }) });
      await loaded(back.host);
      expect(pressed(back.host, "Permissions")).toBe("Ask");
      expect(pressed(back.host, "Model")).toBe("sonnet");
    });

    it("keeps an effort alone, so that the tool and the model still follow the settings", async () => {
      const first = await mountApp("/new", { api: withRoles() });
      await loaded(first.host);
      pick(first.host, "Effort", "low");
      unmountAll();

      const getSettings = () =>
        Promise.resolve(makeSettings({ default_models: { claude: "sonnet" }, roles }));
      const back = await mountApp("/new", { api: withRoles({ getSettings }) });
      await loaded(back.host);
      expect(pressed(back.host, "Effort")).toBe("low");
      expect(pressed(back.host, "Model")).toBe("sonnet");
      unmountAll();

      const codex = await mountApp("/new", {
        api: withRoles({
          getSettings: () => Promise.resolve(makeSettings({ default_runner: "codex", roles })),
        }),
      });
      await loaded(codex.host);
      expect(pressed(codex.host, "Effort")).toBe("low");
      expect(pressed(codex.host, "Tool")).toBe("Codex");
    });

    it("keeps Default as a choice, whatever the settings name", async () => {
      const first = await mountApp("/new", { api: withRoles() });
      await loaded(first.host);
      pick(first.host, "Model", "Default");
      unmountAll();
      const back = await mountApp("/new", { api: withRoles() });
      await loaded(back.host);
      expect(pressed(back.host, "Model")).toBe("Default");
    });

    it("waits for the settings and the tools before it starts with what was kept", async () => {
      const first = await mountApp("/new", { api: withRoles() });
      await loaded(first.host);
      pick(first.host, "Role", "coder");
      type(box(first.host), "Fix the build");
      unmountAll();

      let answer!: () => void;
      const getSettings = () =>
        new Promise<void>((resolve) => (answer = resolve)).then(() =>
          makeSettings({ roles: [role("planner")] }),
        );
      const createSession = vi.fn(() => Promise.resolve(makeDetail(makeSession("s9", 1))));
      const back = await mountApp("/new", { api: withRoles({ getSettings, createSession }) });
      expect(start(back.host).disabled).toBe(true);
      answer();
      await loaded(back.host);
      expect(start(back.host).disabled).toBe(false);
      start(back.host).click();
      await until(() => createSession.mock.calls.length === 1);
      expect(createSession).toHaveBeenCalledWith(expect.objectContaining({ role: "planner" }));
    });

    it("can still start when the settings cannot be read", async () => {
      const { host } = await mountApp("/new", {
        api: withRoles({ getSettings: () => Promise.reject(new Error("no settings")) }),
      });
      type(box(host), "Fix the build");
      await until(() => !start(host).disabled);
    });

    it("leaves alone what is written while an earlier task is still starting", async () => {
      let started!: () => void;
      const createSession = vi.fn(() =>
        new Promise<void>((resolve) => (started = resolve)).then(() =>
          makeDetail(makeSession("s9", 1)),
        ),
      );
      const { host, data } = await mountApp("/new", {
        api: withRoles({ createSession, uploadAttachment: upload }),
      });
      await loaded(host);
      pick(host, "Permissions", "Accept edits");
      pick(host, "Model", "sonnet");
      pick(host, "Idle conversations", "Observe");
      attach(host, "a.png");
      await until(() => host.textContent?.includes("2 KB") === true);
      type(box(host), "Task A");
      start(host).click();
      await go(host, "/search");
      await go(host, "/new");
      await loaded(host);
      type(box(host), "Task B");
      pick(host, "Effort", "low");
      pick(host, "Recoverable check output", "On");
      tick(host, "Advisor for the main agent").click();
      attach(host, "b.png");
      await until(() => host.querySelector('[aria-label="Remove b.png"]') !== null);
      await settle();
      started();
      await settle();
      expect(data.ui.draft("new")).toBe("Task B");
      expect(data.ui.newTask().options).toEqual({
        advisor: true,
        planner: { effort: "low" },
        preferences: { check_output: true },
      });
      expect(data.ui.newTask().files.map((file) => file.attachment.name)).toEqual(["b.png"]);
    });

    it("keeps what is typed in the box while its task is starting", async () => {
      let started!: () => void;
      const createSession = () =>
        new Promise<void>((resolve) => (started = resolve)).then(() =>
          makeDetail(makeSession("s9", 1)),
        );
      const { host, data } = await mountApp("/new", { api: api({ createSession }) });
      type(box(host), "Task A");
      start(host).click();
      type(box(host), "Task B");
      started();
      await until(() => window.location.pathname.startsWith("/tasks/"));
      expect(data.ui.draft("new")).toBe("Task B");
    });

    it("sends what is picked after a kept tool is gone", async () => {
      const first = await mountApp("/new", { api: withRoles() });
      await loaded(first.host);
      pick(first.host, "Tool", "Codex");
      type(box(first.host), "Fix the build");
      unmountAll();

      const createSession = vi.fn(() => Promise.resolve(makeDetail(makeSession("s9", 1))));
      const listRunners = () => Promise.resolve([makeRunner("claude", ["opus", "sonnet"], true)]);
      const back = await mountApp("/new", { api: withRoles({ listRunners, createSession }) });
      await loaded(back.host);
      pick(back.host, "Model", "sonnet");
      pick(back.host, "Effort", "low");
      start(back.host).click();
      await until(() => createSession.mock.calls.length === 1);
      expect(createSession).toHaveBeenCalledWith(
        expect.objectContaining({ runner: "claude", model: "sonnet", effort: "low" }),
      );
    });

    it("does not send a file that expired while the page was open", async () => {
      const createSession = vi.fn(() => Promise.resolve(makeDetail(makeSession("s9", 1))));
      const { host } = await mountApp("/new", {
        api: api({ createSession, uploadAttachment: upload }),
      });
      attach(host, "shot.png");
      await until(() => host.textContent?.includes("2 KB") === true);
      type(box(host), "Look at this");
      const clock = vi.spyOn(Date, "now").mockReturnValue(Date.now() + 25 * 60 * 60 * 1000);
      try {
        start(host).click();
        await settle();
        expect(createSession).not.toHaveBeenCalled();
        expect(page(host).textContent).toContain("attach it again");
        expect(page(host).textContent).toContain("The task was not started");
      } finally {
        clock.mockRestore();
      }
    });

    it("uses the defaults for a role, a tool or a model that is gone", async () => {
      const first = await mountApp("/new", { api: withRoles() });
      await loaded(first.host);
      pick(first.host, "Role", "coder");
      pick(first.host, "Model", "sonnet");
      pick(first.host, "Effort", "low");
      unmountAll();

      const noSonnet = await mountApp("/new", {
        api: withRoles({
          getSettings: () =>
            Promise.resolve(
              makeSettings({ default_models: { claude: "opus" }, roles: [role("planner")] }),
            ),
          listRunners: () => Promise.resolve([makeRunner("claude", ["opus"], true)]),
        }),
      });
      await loaded(noSonnet.host);
      expect(pressed(noSonnet.host, "Role")).toBe("planner");
      expect(pressed(noSonnet.host, "Model")).toBe("opus");
      expect(pressed(noSonnet.host, "Effort")).toBe("low");
      unmountAll();

      const noClaude = await mountApp("/new", {
        api: withRoles({ listRunners: () => Promise.resolve([makeRunner("codex", ["gpt-6"])]) }),
      });
      await loaded(noClaude.host);
      expect(pressed(noClaude.host, "Tool")).toBe("Codex");
      expect(pressed(noClaude.host, "Model")).toBe("Default");
    });

    it("brings an attached file back after a reload and sends it once", async () => {
      const first = await mountApp("/new", { api: api({ uploadAttachment: upload }) });
      attach(first.host, "shot.png");
      await until(() => first.host.textContent?.includes("2 KB") === true);
      type(box(first.host), "Look at this");
      unmountAll();

      const createSession = vi.fn(() => Promise.resolve(makeDetail(makeSession("s9", 1))));
      const back = await mountApp("/new", { api: api({ createSession }) });
      expect(page(back.host).textContent).toContain("shot.png");
      start(back.host).click();
      await until(() => createSession.mock.calls.length === 1);
      expect(createSession).toHaveBeenCalledWith(
        expect.objectContaining({ attachments: ["id-shot.png"] }),
      );
      await settle();
      unmountAll();

      const later = await mountApp("/new", { api: api() });
      expect(page(later.host).textContent).not.toContain("shot.png");
    });

    it("keeps a file whose upload ends while the user is on another screen", async () => {
      let finish!: () => void;
      const uploadAttachment = (name: string) =>
        new Promise<void>((resolve) => (finish = resolve)).then(() => upload(name));
      const { host } = await mountApp("/new", { api: api({ uploadAttachment }) });
      attach(host, "shot.png");
      await go(host, "/search");
      expect(host.textContent).not.toContain("shot.png");
      finish();
      await settle();
      await go(host, "/new");
      await until(() => host.textContent?.includes("shot.png") === true);
      expect(host.textContent).not.toContain("Sending…");
    });

    it("says that a file is gone once the server has dropped it, and does not send it", async () => {
      const first = await mountApp("/new", { api: api({ uploadAttachment: upload }) });
      attach(first.host, "shot.png");
      await until(() => first.host.textContent?.includes("2 KB") === true);
      type(box(first.host), "Look at this");
      unmountAll();

      const now = Date.now();
      const clock = vi.spyOn(Date, "now").mockReturnValue(now + 24 * 60 * 60 * 1000);
      try {
        const createSession = vi.fn(() => Promise.resolve(makeDetail(makeSession("s9", 1))));
        const back = await mountApp("/new", { api: api({ createSession }) });
        expect(page(back.host).textContent).toContain("shot.png");
        expect(page(back.host).textContent).toContain("attach it again");
        start(back.host).click();
        await until(() => createSession.mock.calls.length === 1);
        expect(createSession).toHaveBeenCalledWith(
          expect.not.objectContaining({ attachments: expect.anything() }),
        );
      } finally {
        clock.mockRestore();
      }
    });

    it("begins from the defaults, with no file, when the task starts from an issue", async () => {
      const first = await mountApp("/new", { api: withRoles({ uploadAttachment: upload }) });
      await loaded(first.host);
      pick(first.host, "Role", "coder");
      tick(first.host, "Advisor for the main agent").click();
      attach(first.host, "shot.png");
      await until(() => first.host.textContent?.includes("2 KB") === true);
      unmountAll();

      const forgetAttachment = vi.fn(() => Promise.resolve());
      const issueApi = withRoles({ forgetAttachment });
      const { host } = await mountApp(`/new?text=${encodeURIComponent(LINK)}`, { api: issueApi });
      await loaded(host);
      expect(box(host).value).toBe(LINK);
      expect(pressed(host, "Role")).toBe("planner");
      expect(tick(host, "Advisor for the main agent").checked).toBe(false);
      expect(page(host).textContent).not.toContain("shot.png");
      expect(forgetAttachment).toHaveBeenCalledWith("id-shot.png");

      // What is then chosen for the issue's task stays: a reload must not fill the box again.
      pick(host, "Role", "coder");
      type(box(host), `${LINK} on phones`);
      const reloaded = window.location.pathname + window.location.search;
      unmountAll();
      const back = await mountApp(reloaded, { api: issueApi });
      await loaded(back.host);
      expect(box(back.host).value).toBe(`${LINK} on phones`);
      expect(pressed(back.host, "Role")).toBe("coder");
    });
  });

  it("shows the linked issue only while the text holds its link", async () => {
    const { host } = await mountApp("/new", { api: api() });
    expect(page(host).textContent).not.toContain("Linked issue");
    type(box(host), `Fix it. ${LINK}`);
    await until(() => page(host).textContent?.includes("Search is slow") === true);
    const shown = page(host).textContent ?? "";
    expect(shown).toContain("Linked issue");
    expect(shown).toContain("web");
    expect(shown).toContain("Open");
    expect(shown).toContain("#85");
    type(box(host), "Fix it.");
    expect(page(host).textContent).not.toContain("Linked issue");
  });

  it("says when the issue's repo is not among the repos", async () => {
    const { host } = await mountApp("/new", { api: api({ listRepos: () => Promise.resolve([]) }) });
    type(box(host), LINK);
    await until(() => page(host).textContent?.includes("not among your repos") === true);
    expect(page(host).textContent).toContain("acme/web");
  });

  it("continues at a usage limit by default and sends the choice only when it is unchecked", async () => {
    const createSession = vi.fn(() =>
      Promise.resolve(makeDetail(makeSession("new1", 1, { title: "Wait" }))),
    );
    const { host } = await mountApp("/new", { api: api({ createSession }) });
    await until(() => tick(host, "Continue when usage is back") !== undefined);
    expect(tick(host, "Continue when usage is back").checked).toBe(true);
    tick(host, "Continue when usage is back").click();
    flush();
    expect(tick(host, "Continue when usage is back").checked).toBe(false);
    type(box(host), "Fix the build");
    start(host).click();
    await settle();
    expect(createSession).toHaveBeenCalledWith(expect.objectContaining({ auto_resume: false }));
  });

  it("has the advisor off by default, says what it is, and sends the choice only when it is on", async () => {
    const createSession = vi.fn(() =>
      Promise.resolve(makeDetail(makeSession("new1", 1, { title: "Ask" }))),
    );
    const { host } = await mountApp("/new", { api: api({ createSession }) });
    await until(() => tick(host, "Advisor for the main agent") !== undefined);
    expect(tick(host, "Advisor for the main agent").checked).toBe(false);
    expect(page(host).textContent).toContain("costs more");
    tick(host, "Advisor for the main agent").click();
    flush();
    expect(tick(host, "Advisor for the main agent").checked).toBe(true);
    type(box(host), "Fix the build");
    start(host).click();
    await settle();
    expect(createSession).toHaveBeenCalledWith(expect.objectContaining({ advisor: true }));
  });

  it("starts the planner on the settings' choice and lets the user change tool, model and effort", async () => {
    const createSession = vi.fn(() =>
      Promise.resolve(makeDetail(makeSession("new1", 1, { title: "Fix the build" }))),
    );
    const { host } = await mountApp("/new", { api: api({ createSession }) });
    await until(() => choice(host, "Tool", "Claude Code") !== undefined);
    expect(choice(host, "Tool", "Claude Code").getAttribute("aria-pressed")).toBe("true");
    expect(choice(host, "Model", "opus").getAttribute("aria-pressed")).toBe("true");
    expect(choice(host, "Effort", "high").getAttribute("aria-pressed")).toBe("true");
    expect(page(host).textContent).toContain("Claude Code · opus · effort high");
    choice(host, "Effort", "xhigh").click();
    choice(host, "Model", "sonnet").click();
    flush();
    type(box(host), "Fix the build");
    start(host).click();
    await settle();
    expect(createSession).toHaveBeenCalledWith({
      prompt: "Fix the build",
      repos: [],
      runner: "claude",
      model: "sonnet",
      effort: "xhigh",
    });
  });

  it("selects the planner role, lets the user choose another, and starts the task in it", async () => {
    const createSession = vi.fn(() =>
      Promise.resolve(makeDetail(makeSession("new1", 1, { title: "Fix the build" }))),
    );
    const getSettings = () =>
      Promise.resolve(
        makeSettings({
          default_models: { claude: "opus" },
          roles: [
            { name: "planner", instructions: "", description: "", hint: "" },
            {
              name: "coder",
              runner: "claude",
              model: "sonnet",
              effort: "low",
              instructions: "",
              description: "",
              hint: "",
            },
          ],
        }),
      );
    const { host } = await mountApp("/new", { api: api({ createSession, getSettings }) });
    await until(() => choice(host, "Role", "planner") !== undefined);
    expect(choice(host, "Role", "planner").getAttribute("aria-pressed")).toBe("true");
    expect(choice(host, "Model", "opus").getAttribute("aria-pressed")).toBe("true");
    choice(host, "Role", "coder").click();
    flush();
    // The role's own model and effort are the first choice.
    expect(choice(host, "Model", "sonnet").getAttribute("aria-pressed")).toBe("true");
    expect(choice(host, "Effort", "low").getAttribute("aria-pressed")).toBe("true");
    expect(page(host).textContent).toContain("The coder will run on");
    type(box(host), "Fix the build");
    start(host).click();
    await settle();
    expect(createSession).toHaveBeenCalledWith({
      prompt: "Fix the build",
      repos: [],
      runner: "claude",
      model: "sonnet",
      effort: "low",
      role: "coder",
    });
  });

  it("shows no role choice when the settings have no role", async () => {
    const { host } = await mountApp("/new", { api: api() });
    await until(() => choice(host, "Tool", "Claude Code") !== undefined);
    expect(host.querySelector('[role="group"][aria-label="Role"]')).toBeNull();
  });

  it("gives another tool its own models and defaults", async () => {
    const { host } = await mountApp("/new", { api: api() });
    await until(() => choice(host, "Tool", "Codex") !== undefined);
    choice(host, "Tool", "Codex").click();
    flush();
    expect(choice(host, "Model", "gpt-6")).toBeDefined();
    expect(
      [...find(host, '[role="group"][aria-label="Model"]').querySelectorAll("button")].map(
        (button) => button.textContent,
      ),
    ).toEqual(["Default", "gpt-6"]);
    expect(choice(host, "Model", "Default").getAttribute("aria-pressed")).toBe("true");
  });

  describe("with a runner catalog", () => {
    const withCatalog = (patch: Partial<Api> = {}) =>
      api({ listRunners: () => Promise.resolve([claude]), ...patch });
    const models = (host: HTMLElement) =>
      [...find(host, '[role="group"][aria-label="Model"]').querySelectorAll("[aria-pressed]")].map(
        (button) => button.textContent,
      );
    const fold = (host: HTMLElement) =>
      [...host.querySelectorAll("button")].find((button) =>
        button.textContent?.endsWith(" more"),
      ) as HTMLButtonElement;

    it("shows the newest model of each family and folds the rest behind a button", async () => {
      const { host } = await mountApp("/new", { api: withCatalog() });
      await until(() => choice(host, "Model", "Opus 5.6") !== undefined);
      expect(models(host)).toEqual(["Default", ...claudeShown]);
      expect(fold(host).textContent).toBe("2 more");
      expect(fold(host).getAttribute("aria-expanded")).toBe("false");
      fold(host).click();
      flush();
      expect(models(host)).toEqual(["Default", ...claudeShown, ...claudeFolded]);
      expect(fold(host).getAttribute("aria-expanded")).toBe("true");
    });

    it("keeps the saved model in view when it is a folded one", async () => {
      const getSettings = () =>
        Promise.resolve(makeSettings({ default_models: { claude: "claude-opus-4-8" } }));
      const { host } = await mountApp("/new", { api: withCatalog({ getSettings }) });
      await until(() => choice(host, "Model", "Opus 4.8") !== undefined);
      expect(models(host)).toEqual(["Default", ...claudeShown, "Opus 4.8"]);
      expect(choice(host, "Model", "Opus 4.8").getAttribute("aria-pressed")).toBe("true");
      expect(fold(host).textContent).toBe("1 more");
    });

    it("starts the task on a model picked from the fold", async () => {
      const createSession = vi.fn(() => Promise.resolve(makeDetail(makeSession("new1", 1))));
      const { host } = await mountApp("/new", { api: withCatalog({ createSession }) });
      await until(() => fold(host) !== undefined);
      fold(host).click();
      flush();
      choice(host, "Model", "claude-opus-5-6").click();
      flush();
      type(box(host), "Fix the build");
      start(host).click();
      await settle();
      expect(createSession).toHaveBeenCalledWith(
        expect.objectContaining({ runner: "claude", model: "claude-opus-5-6" }),
      );
    });
  });

  it("starts the task with the linked issue and opens it", async () => {
    const createSession = vi.fn(() =>
      Promise.resolve(makeDetail(makeSession("new1", 1, { title: "Fix it" }))),
    );
    const { host } = await mountApp("/new", { api: api({ createSession }) });
    type(box(host), LINK);
    await until(() => page(host).textContent?.includes("Search is slow") === true);
    start(host).click();
    await settle();
    expect(createSession).toHaveBeenCalledWith(
      expect.objectContaining({ prompt: LINK, issues: [{ repo_id: "web", number: 85 }] }),
    );
    await until(() => window.location.pathname === "/tasks/new1");
    // Its Flow then moves to the lead's chat once that agent exists (FlowTool.test.tsx).
    expect(justStarted("new1")).toBe(true);
    clearStarted();
  });

  describe("with several linked issues", () => {
    const apiRepo = makeRepo("api", { remote_url: "git@github.com:acme/api.git" });
    const detailOf = (repo: string, number: number): IssueDetail => ({
      ...issue,
      issue: {
        ...issue.issue,
        number,
        title: `Title ${repo} ${number}`,
        url: `https://github.com/acme/${repo}/issues/${number}`,
      },
    });
    const several = (patch: Partial<Api> = {}): Partial<Api> =>
      api({
        listRepos: () => Promise.resolve([web, apiRepo]),
        getIssue: (repoId, number) => Promise.resolve(detailOf(repoId, number)),
        ...patch,
      });
    const rows = (host: HTMLElement): string[] =>
      [...host.querySelectorAll('ul[aria-label="Linked issues"] > li')].map(
        (row) => row.textContent ?? "",
      );
    const linksOf = (...refs: [string, number][]) =>
      refs.map(([repo, number]) => `https://github.com/acme/${repo}/issues/${number}`).join(" ");

    it("shows one row per issue, in order, two of them in one repo, under a plural label", async () => {
      const { host } = await mountApp("/new", { api: several() });
      type(box(host), `Fix ${linksOf(["web", 85], ["api", 7], ["web", 86])}`);
      await until(() => rows(host).filter((row) => row.includes("Title")).length === 3);
      expect(rows(host).map((row) => row.match(/Title \w+ \d+/)?.[0])).toEqual([
        "Title web 85",
        "Title api 7",
        "Title web 86",
      ]);
      expect(page(host).textContent).toContain("Linked issues");
      expect(rows(host)[2]).toContain("#86");
    });

    it("reads each issue once however much more is typed", async () => {
      const getIssue = vi.fn((repoId: string, number: number) =>
        Promise.resolve(detailOf(repoId, number)),
      );
      const { host } = await mountApp("/new", { api: several({ getIssue }) });
      type(box(host), linksOf(["web", 85], ["api", 7]));
      await until(() => rows(host).filter((row) => row.includes("Title")).length === 2);
      for (const more of [" a", " ab", " abc", " abc d"]) {
        type(box(host), `${linksOf(["web", 85], ["api", 7])}${more}`);
        await settle();
      }
      // Adding a third reads only the third.
      type(box(host), `${linksOf(["web", 85], ["api", 7], ["web", 3])} x`);
      await until(() => rows(host).filter((row) => row.includes("Title")).length === 3);
      expect(getIssue.mock.calls.map(([repoId, number]) => `${repoId}#${number}`)).toEqual([
        "web#85",
        "api#7",
        "web#3",
      ]);
    });

    it("shows a failing read in its own row and keeps the others", async () => {
      const getIssue = (repoId: string, number: number) =>
        number === 86
          ? Promise.reject(new Error("GitHub said no"))
          : Promise.resolve(detailOf(repoId, number));
      const { host } = await mountApp("/new", { api: several({ getIssue }) });
      type(box(host), linksOf(["web", 85], ["web", 86], ["api", 7]));
      await until(() => rows(host).some((row) => row.includes("Could not read")));
      await until(() => rows(host).filter((row) => row.includes("Title")).length === 2);
      expect(rows(host)[0]).toContain("Title web 85");
      expect(rows(host)[1]).toContain("Could not read: GitHub said no");
      expect(rows(host)[2]).toContain("Title api 7");
    });

    it("says on its own row that a repo is not registered, and sends only what it read", async () => {
      const createSession = vi.fn(() => Promise.resolve(makeDetail(makeSession("new1", 1))));
      const getIssue = vi.fn((repoId: string, number: number) =>
        Promise.resolve(detailOf(repoId, number)),
      );
      const { host } = await mountApp("/new", { api: several({ createSession, getIssue }) });
      const text = `${linksOf(["web", 85])} https://github.com/other/thing/issues/4 ${linksOf(["api", 7])}`;
      type(box(host), text);
      await until(() => rows(host).filter((row) => row.includes("Title")).length === 2);
      expect(rows(host)[1]).toContain("other/thing");
      expect(rows(host)[1]).toContain("not among your repos");
      expect(getIssue).toHaveBeenCalledTimes(2);
      await until(() => !start(host).disabled);
      start(host).click();
      await until(() => createSession.mock.calls.length === 1);
      expect(createSession).toHaveBeenCalledWith(
        expect.objectContaining({
          prompt: text,
          issues: [
            { repo_id: "web", number: 85 },
            { repo_id: "api", number: 7 },
          ],
        }),
      );
      expect((createSession.mock.calls as unknown[][])[0]?.[0]).not.toHaveProperty("issue");
    });

    it("shows the first ten and says how many more are not sent", async () => {
      const createSession = vi.fn(() => Promise.resolve(makeDetail(makeSession("new1", 1))));
      const getIssue = vi.fn((repoId: string, number: number) =>
        Promise.resolve(detailOf(repoId, number)),
      );
      const { host } = await mountApp("/new", { api: several({ createSession, getIssue }) });
      type(
        box(host),
        linksOf(...Array.from({ length: 12 }, (_, index): [string, number] => ["web", index + 1])),
      );
      await until(() => rows(host).filter((row) => row.includes("Title")).length === 10);
      expect(rows(host)).toHaveLength(10);
      expect(page(host).textContent).toContain("and 2 more not sent");
      expect(getIssue).toHaveBeenCalledTimes(10);
      await until(() => !start(host).disabled);
      start(host).click();
      await until(() => createSession.mock.calls.length === 1);
      const sent = (createSession.mock.calls[0] as unknown as [{ issues: unknown[] }])[0].issues;
      expect(sent).toHaveLength(10);
    });
  });

  it("says why the task could not be started, quoting the server", async () => {
    const createSession = () =>
      Promise.reject(new HttpError(403, "this browser is not paired with Calin", true));
    const { host } = await mountApp("/new", { api: api({ createSession }) });
    type(box(host), "Fix the build");
    start(host).click();
    await settle();
    expect(find(host, '[role="alert"]').textContent).toBe(
      "Could not start the task: this browser is not paired with Calin How to pair this browser.",
    );
    expect(start(host).disabled).toBe(false);
  });

  it("has the paperclip first in the tool row at the bottom of the one box", async () => {
    const { host } = await mountApp("/new", { api: api() });
    await until(() => host.querySelector('[data-part="composer-tools"]') !== null);
    const composer = host.querySelector('[data-part="composer"]')!;
    expect(composer.querySelector("textarea")).not.toBeNull();
    expect(
      composer.querySelector('[data-part="composer-tools"] button')!.getAttribute("aria-label"),
    ).toBe("Attach a file");
  });

  it("sends an attached file with the task", async () => {
    const uploadAttachment = vi.fn(() =>
      Promise.resolve({ id: "a1", name: "shot.png", content_type: "image/png", size: 2048 }),
    );
    const createSession = vi.fn(() => Promise.resolve(makeDetail(makeSession("new1", 1))));
    const { host } = await mountApp("/new", { api: api({ uploadAttachment, createSession }) });
    const picker = find<HTMLInputElement>(host, 'input[type="file"]');
    Object.defineProperty(picker, "files", {
      value: [new File(["x"], "shot.png", { type: "image/png" })],
    });
    picker.dispatchEvent(new Event("change", { bubbles: true }));
    await until(() => host.textContent?.includes("shot.png") === true);
    type(box(host), "Look at this");
    start(host).click();
    await settle();
    expect(uploadAttachment).toHaveBeenCalledWith("shot.png", expect.any(File));
    expect(createSession).toHaveBeenCalledWith(expect.objectContaining({ attachments: ["a1"] }));
  });

  it("stages a pasted screenshot and says which upload the server refused", async () => {
    const uploadAttachment = vi.fn((name: string) =>
      name === "image.png"
        ? Promise.resolve({ id: "a9", name, content_type: "image/png", size: 10 })
        : Promise.reject(new Error("too big")),
    );
    const { host } = await mountApp("/new", { api: api({ uploadAttachment }) });
    const paste = (file: File) => {
      const event = new Event("paste", { bubbles: true, cancelable: true });
      Object.defineProperty(event, "clipboardData", { value: { files: [file] } });
      box(host).dispatchEvent(event);
    };
    paste(new File(["x"], "image.png", { type: "image/png" }));
    await until(() => host.textContent?.includes("image.png") === true);
    paste(new File(["y"], "huge.bin"));
    await until(() => host.textContent?.includes("Could not attach: too big") === true);
  });

  it("says when the server has no coding tool, and points to Set up", async () => {
    const { host } = await mountApp("/new", {
      api: api({
        listRunners: () => Promise.resolve([makeRunner("mock", [], true)]),
        health: () => Promise.resolve(makeHealth({ version: "9.9.9", dry_run: false })),
      }),
    });
    await until(() => page(host).textContent?.includes("no coding tool") === true);
    expect(
      [...page(host).querySelectorAll("a")].some((link) => link.getAttribute("href") === "/setup"),
    ).toBe(true);
  });

  it("offers to add repos when there are none", async () => {
    const { host } = await mountApp("/new", { api: api({ listRepos: () => Promise.resolve([]) }) });
    await until(() => page(host).textContent?.includes("No repo is set up yet") === true);
  });
});
