import { sessionTopic, TOPIC_SESSIONS } from "@calin/client/api/socket";
import type { EventBody } from "@calin/client/gen/EventBody";
import type { SessionDetail } from "@calin/client/gen/SessionDetail";
import type { WorkLink } from "@calin/client/gen/WorkLink";
import {
  conflict,
  deferred,
  makeBrowserStatus,
  makeDetail,
  makeEvent,
  makeHealth,
  makeSession,
  makeSessionRepo,
} from "@calin/client/testing/fixtures";
import { makeGraph, makeTeamMember } from "@calin/client/testing/orchestration";
import { makePullDetail, makeWorkPull } from "@calin/client/testing/work";
import { describe, expect, it, vi } from "vite-plus/test";
import { DESK, mountApp, PHONE, until } from "../../test/app";
import { find, settle, unmountAll } from "../../test/render";
import { STEP_LOOK } from "./info";

const session = makeSession("s1", 1000, {
  title: "Export invoices",
  status: "running",
  role: "planner",
});
const detail = {
  ...makeDetail(session, [
    makeSessionRepo("r1", { repo_id: "api", name: "api", session_id: "s1" }),
    makeSessionRepo("r2", { repo_id: "infra", name: "infra", session_id: "s1" }),
  ]),
  steps: [
    {
      title: "Plan",
      state: "done" as const,
      started_at: 0,
      finished_at: 720_000,
      spent_ms: 720_000,
    },
    {
      title: "Review",
      state: "needs_user" as const,
      started_at: 720_000,
      finished_at: null,
      spent_ms: null,
    },
  ],
};
const api = {
  getSession: () => Promise.resolve(detail),
  sessionPullRequests: () =>
    Promise.resolve([
      makeWorkPull("api", 412, { title: "Export invoices as PDF", state: "draft" as const }),
    ]),
  listArtifacts: () =>
    Promise.resolve([
      {
        session_id: "s1",
        session_title: "Export invoices",
        session_repo_id: "r1",
        repo: "api",
        path: ".archify/architecture-x-1/x.html",
        kind: "html" as const,
        size: 10,
        modified: 1,
        for_user: true,
      },
    ]),
  getGraph: () => Promise.resolve(makeGraph()),
  getTeam: () => Promise.resolve([makeTeamMember("s1", { agent_id: "a1", role: "planner" })]),
};
const text = (element: Element) => (element.textContent ?? "").replace(/\s+/g, " ").trim();

const checklist = (done = false): SessionDetail => ({
  ...detail,
  steps: [
    { ...detail.steps[0], todos: [{ kind: "agent", id: "pdf", text: "Generate PDF", done: true }] },
    {
      ...detail.steps[1],
      state: done ? "running" : "needs_user",
      todos: [
        { kind: "manual", id: "pdf", text: "Check PDF", done, blocking: true },
        { kind: "manual", id: "note", text: "Add note", done: false, blocking: false },
      ],
    },
  ],
});

const todos = (host: HTMLElement) => find(host, 'section[aria-label="To do"]');
const todo = (host: HTMLElement, label: string) =>
  find<HTMLInputElement>(todos(host), `input[aria-label="${label}"]`);

describe("the Info tab", () => {
  it("replaces the native plan with step checklists and follows changes from another browser", async () => {
    let read: SessionDetail = detail;
    const { host, socket } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: { ...api, getSession: async () => read },
    });
    await until(() => text(host).includes("set by planner"));
    const topic = sessionTopic("s1");
    const emit = (seq: number, body: EventBody) => {
      socket.emit(topic, { op: "event", topic, event: makeEvent(seq, body) });
      socket.emit(TOPIC_SESSIONS, {
        op: "session_upserted",
        session: { ...session, head_seq: seq },
      });
    };
    emit(1, { type: "plan_updated", entries: [{ content: "Draft", status: "in_progress" }] });
    await settle();
    expect(host.querySelector('input[aria-label="Draft"]')).toBeNull();
    socket.emit(topic, { op: "subscribed", topic, head_seq: 1 });
    await settle();
    expect(todo(host, "Draft").disabled).toBe(true);
    read = checklist();
    emit(2, { type: "steps_set", steps: read.steps ?? [] });
    await until(() => text(todos(host)).includes("Generate PDF"));
    expect(text(todos(host))).toMatch(/Plan.*Generate PDF.*Review.*Check PDF.*Blocks Review/);
    expect(text(todos(host))).not.toContain("Draft");
    expect(todo(host, "Generate PDF").disabled).toBe(true);
    expect(todo(host, "Generate PDF").checked).toBe(true);
    expect(todo(host, "Check PDF").checked).toBe(false);
    expect(todo(host, "Check PDF").style.accentColor).toBe(STEP_LOOK.needs_user.color);
    const label = todo(host, "Check PDF").closest("label")!;
    expect(
      [...label.querySelectorAll("span")].find((s) => text(s) === "Check PDF")?.style.color,
    ).toBe(STEP_LOOK.needs_user.color);
    expect(todo(host, "Add note").style.accentColor).not.toBe(STEP_LOOK.needs_user.color);
    read = checklist(true);
    emit(3, {
      type: "todo_changed",
      todo: { step: "Review", id: "pdf", done: true },
      resumed: true,
    });
    await until(() => todo(host, "Check PDF").checked);
    expect(text(todos(host))).not.toContain("Blocks Review");
    expect(text(find(host, 'section[aria-label="Steps"]'))).toContain("running");
    read = detail;
    emit(4, { type: "steps_set", steps: detail.steps });
    await until(() => text(todos(host)).includes("Draft"));
    expect(text(todos(host))).not.toContain("Check PDF");
  });

  it("keeps a late read from replacing a newer check", async () => {
    const stale = deferred<SessionDetail>();
    let read = Promise.resolve(checklist());
    const { host, socket } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: { ...api, getSession: () => read },
    });
    await until(() => text(host).includes("set by planner"));
    read = stale.promise;
    socket.emit(TOPIC_SESSIONS, { op: "session_upserted", session: { ...session, head_seq: 1 } });
    await settle();
    read = Promise.resolve(checklist(true));
    socket.emit(TOPIC_SESSIONS, { op: "session_upserted", session: { ...session, head_seq: 2 } });
    await until(() => todo(host, "Check PDF").checked);
    stale.resolve(checklist());
    await settle();
    expect(todo(host, "Check PDF").checked).toBe(true);
  });

  it("saves a phone label tap once, reads back the result and undoes the check on request", async () => {
    const save = deferred();
    let read = checklist();
    const setTodo = vi.fn(() => save.promise);
    const { host } = await mountApp("/tasks/s1", {
      width: PHONE,
      sessions: [session],
      api: { ...api, getSession: async () => read, setTodo },
    });
    await until(() => text(host).includes("set by planner"));
    const box = () => todo(host, "Check PDF");
    box().closest("label")!.click();
    await settle();
    expect(box().checked).toBe(true);
    expect(box().disabled).toBe(true);
    box().click();
    expect(setTodo).toHaveBeenCalledTimes(1);
    expect(setTodo).toHaveBeenCalledWith("s1", { step: "Review", id: "pdf", done: true });
    read = checklist(true);
    save.resolve();
    await until(() => box().checked && !box().disabled);
    read = checklist();
    box().click();
    await until(() => !box().checked && !box().disabled);
    expect(setTodo).toHaveBeenLastCalledWith("s1", { step: "Review", id: "pdf", done: false });
  });

  it("restores a refused change and refreshes the checklist after a conflict", async () => {
    let read = checklist();
    const setTodo = vi
      .fn()
      .mockRejectedValueOnce(new Error("this browser is not paired"))
      .mockRejectedValueOnce(conflict("Checklist changed"));
    const { host } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: { ...api, getSession: async () => read, setTodo },
    });
    await until(() => text(host).includes("set by planner"));
    todo(host, "Add note").click();
    await until(() => text(todos(host)).includes("How to pair this browser"));
    expect(todo(host, "Add note").checked).toBe(false);
    read = detail;
    todo(host, "Add note").click();
    await until(() => !text(todos(host)).includes("Add note"));
    await until(() => text(todos(host)).includes("Checklist changed"));
  });

  it("keeps the previous task's checks and pending errors out of the next task", async () => {
    const save = deferred();
    const load = deferred<SessionDetail>();
    const other = makeSession("s2", 2000, { title: "Next task" });
    const { host } = await mountApp("/tasks/s1", {
      sessions: [session, other],
      api: {
        ...api,
        getSession: async (id) => (id === session.id ? checklist() : load.promise),
        setTodo: () => save.promise,
      },
    });
    await until(() => text(host).includes("set by planner"));
    todo(host, "Add note").click();
    window.history.pushState(null, "", "/tasks/s2");
    window.dispatchEvent(new PopStateEvent("popstate"));
    await until(() => !text(todos(host)).includes("Add note"));
    load.resolve({ ...checklist(), session: other });
    await until(() => text(todos(host)).includes("Add note"));
    save.reject(conflict("Previous task changed"));
    await settle();
    expect(text(todos(host))).not.toContain("Previous task changed");
    expect(todo(host, "Add note").checked).toBe(false);
    expect(todo(host, "Add note").disabled).toBe(false);
  });

  it.each(["archived", "unpaired", "cancelled"])("disables manual checks when %s", async (why) => {
    const task = makeSession("s1", 1000, {
      ...session,
      archived: why === "archived",
      status: why === "cancelled" ? "cancelled" : session.status,
    });
    const { host } = await mountApp("/tasks/s1", {
      sessions: [task],
      api: {
        ...api,
        getBrowser: async () => makeBrowserStatus({ paired: why !== "unpaired" }),
        getSession: async () => ({ ...checklist(), session: task }),
      },
    });
    await until(() => text(host).includes("set by planner"));
    expect(todo(host, "Check PDF").disabled).toBe(true);
  });

  it("shows the steps, the pull requests repo by repo, and the artifacts", async () => {
    const { host } = await mountApp("/tasks/s1", { sessions: [session], api });
    await until(() => text(host).includes("Export invoices as PDF"));
    const panel = host.querySelector('[aria-label="Task details"]')!;
    for (const words of ["set by planner", "Plan", "12 min", "Review", "needs you"])
      expect(text(panel)).toContain(words);
    expect(text(panel)).toContain("1 of 2 repos");
    expect(text(panel)).toContain("Draft");
    expect(text(panel)).toContain("No pull request yet");
    await until(() => text(panel).includes("x.html"));
    expect(text(panel)).toContain("Page · by Export invoices");
    const link = [...panel.querySelectorAll("a")].find((one) => text(one).includes("#412"));
    // The link opens the pull request over the task: the address stays the task's.
    expect(link?.getAttribute("href")).toBe("/tasks/s1?pull=acme%2Fapi%2F412");
    // Straight to GitHub, beside the link to the preview and not inside it.
    const out = panel.querySelector('[data-pull="412"] a[aria-label="Open #412 on GitHub"]');
    expect(out?.getAttribute("href")).toBe("https://github.com/acme/api/pull/412");
    expect(out?.getAttribute("target")).toBe("_blank");
    expect(link?.contains(out ?? null)).toBe(false);
  });

  const openArtifact = async (host: HTMLElement, label = "x.html") => {
    const section = find(host, 'section[aria-label="Artifacts"]');
    await until(() => text(section).includes(label));
    const row = [...section.querySelectorAll("button")].find((one) => text(one).includes(label))!;
    row.click();
    await settle();
    const dialog = find(document.body, '[role="dialog"][aria-label="Artifact, full size"]');
    return { row, dialog };
  };

  it.each([DESK, PHONE])("opens the selected Info artifact in place at width %i", async (width) => {
    const [page] = await api.listArtifacts();
    const child = makeSession("child", 2000, {
      title: "Coder",
      parent_session_id: "s1",
      root_session_id: "s1",
    });
    const repo = makeSessionRepo("r3", {
      session_id: child.id,
      path: "/code/api/.worktrees/child",
    });
    const other = {
      ...page,
      session_id: child.id,
      session_repo_id: repo.id,
      session_title: child.title,
    };
    const { host } = await mountApp("/tasks/s1", {
      sessions: [session, child],
      width,
      api: {
        ...api,
        getSession: async (id) => (id === child.id ? makeDetail(child, [repo]) : detail),
        listArtifacts: async () => [page, other],
      },
    });
    const url = location.href;
    const { row, dialog } = await openArtifact(host, "by Coder");
    expect(location.href).toBe(url);
    expect(find(dialog, "iframe").getAttribute("src")).toBe(
      "/api/v1/sessions/child/artifacts/file?repo=r3&path=.archify%2Farchitecture-x-1%2Fx.html",
    );
    expect(find(dialog, "iframe").getAttribute("sandbox")).toBe("allow-scripts");
    expect(find(dialog, 'a[aria-label="Open in new tab"]').getAttribute("href")).toBe(
      "/tasks/s1/artifacts/view?open=child%7Cr3%7C.archify%2Farchitecture-x-1%2Fx.html",
    );
    await until(
      () =>
        dialog.querySelector(
          '[title="/code/api/.worktrees/child/.archify/architecture-x-1/x.html"]',
        ) !== null,
    );
    find<HTMLButtonElement>(dialog, 'button[aria-label="Close"]').click();
    await settle();
    expect(dialog.isConnected).toBe(false);
    expect(row.isConnected).toBe(true);
    expect(location.href).toBe(url);
  });

  it("lists and counts only the files for the user", async () => {
    const [page] = await api.listArtifacts();
    const other = { ...page, path: "scratch/draft.md", for_user: false };
    const show = async (list: (typeof page)[]) => {
      const { host } = await mountApp("/tasks/s1", {
        sessions: [session],
        api: { ...api, listArtifacts: async () => list },
      });
      const section = find(host, 'section[aria-label="Artifacts"]');
      const words = list.includes(page) ? "x.html" : "Artifacts tool";
      await until(() => text(section).includes(words));
      expect(text(section)).not.toContain("draft.md");
      const title = text(find(section, "button[aria-expanded]"));
      unmountAll();
      return title;
    };
    expect(await show([other, page])).toContain("1");
    expect(await show([other])).toContain("0");
  });

  it("shows a plain path when the artifact's repo is no longer attached", async () => {
    const [page] = await api.listArtifacts();
    const { host } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: { ...api, listArtifacts: async () => [{ ...page, session_repo_id: "detached" }] },
    });
    const { dialog } = await openArtifact(host);
    expect(text(dialog)).toContain(page.path);
    expect(dialog.querySelector('a[href^="vscode:"], a[href^="zed:"]')).toBeNull();
  });

  it("opens a child work folder file without fetching repos and closes on Escape", async () => {
    const [page] = await api.listArtifacts();
    const file = { ...page, session_id: "child", session_repo_id: null, repo: null };
    const getSession = vi.fn(async (_id: string) => detail);
    const { host } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: { ...api, getSession, listArtifacts: async () => [file] },
    });
    const { dialog } = await openArtifact(host);
    expect(text(dialog)).toContain(file.path);
    document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
    await until(() => !dialog.isConnected);
    expect(location.pathname + location.search).toBe("/tasks/s1");
    expect(getSession).not.toHaveBeenCalledWith("child");
  });

  it("dismisses the Info artifact when switching tasks before the next list loads", async () => {
    const next = makeSession("s2", 2000);
    const pending = deferred<Awaited<ReturnType<typeof api.listArtifacts>>>();
    const { host } = await mountApp("/tasks/s1", {
      sessions: [session, next],
      api: {
        ...api,
        listArtifacts: (id) => (id === session.id ? api.listArtifacts() : pending.promise),
      },
    });
    const { dialog } = await openArtifact(host);
    window.history.pushState(null, "", "/tasks/s2");
    window.dispatchEvent(new PopStateEvent("popstate"));
    await until(() => !dialog.isConnected);
    expect(text(find(host, 'section[aria-label="Artifacts"]'))).not.toContain("x.html");
    pending.resolve([]);
  });

  it("does not label an unread link open while waiting for GitHub", async () => {
    const { host } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: {
        ...api,
        sessionPullRequests: async () => [makeWorkPull("api", 412, { unread: true })],
      },
    });
    await until(() => host.querySelector('[data-pull="412"]') !== null);
    const row = text(find(host, '[data-pull="412"]'));
    expect(row).not.toContain("Open");
    expect(row).toContain("Not read yet");
  });

  it("shows a merge announced while the task's first pull request read is pending", async () => {
    const stale = deferred<Awaited<ReturnType<typeof api.sessionPullRequests>>>();
    const sessionPullRequests = vi.fn(() => stale.promise);
    const { host, socket } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: { ...api, sessionPullRequests },
    });
    await until(() => sessionPullRequests.mock.calls.length > 0);
    sessionPullRequests.mockResolvedValue([makeWorkPull("api", 412, { state: "merged" })]);
    socket.emit(TOPIC_SESSIONS, { op: "work_changed", repo_id: "api" });
    stale.resolve([makeWorkPull("api", 412, { state: "open" })]);
    await until(() => text(find(host, '[data-pull="412"]')).includes("Merged"));
  });

  it("reads its pull requests again when the server says its repo's pull requests changed", async () => {
    let state: "open" | "merged" = "open";
    const sessionPullRequests = vi.fn(() =>
      Promise.resolve([makeWorkPull("api", 412, { title: "Export invoices as PDF", state })]),
    );
    const { host, socket } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: { ...api, sessionPullRequests },
    });
    const panel = host.querySelector('[aria-label="Task details"]')!;
    await until(() => text(panel).includes("Open"));
    const reads = sessionPullRequests.mock.calls.length;
    // Another repo's change is none of this task's business.
    socket.emit(TOPIC_SESSIONS, { op: "work_changed", repo_id: "elsewhere" });
    expect(sessionPullRequests).toHaveBeenCalledTimes(reads);
    state = "merged";
    socket.emit(TOPIC_SESSIONS, { op: "work_changed", repo_id: "api" });
    await until(() => text(panel).includes("Merged"));
    expect(sessionPullRequests).toHaveBeenCalledTimes(reads + 1);
  });

  it("opens a pull request of the task at full size over it, without leaving the task", async () => {
    const pull = makeWorkPull("api", 412, { title: "Export invoices as PDF" });
    const getPullRequest = vi.fn(() =>
      Promise.resolve(makePullDetail(pull, { body: "Adds the **PDF** export." })),
    );
    const { host } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: {
        ...api,
        getPullRequest,
        listWorkPullRequests: () => Promise.resolve({ items: [pull], problems: [], updated_at: 1 }),
      },
    });
    const panel = host.querySelector('[aria-label="Task details"]')!;
    await until(() => text(panel).includes("#412"));
    expect(document.querySelector('[role="dialog"]')).toBeNull();
    [...panel.querySelectorAll("a")].find((one) => text(one).includes("#412"))!.click();
    await until(
      () => document.querySelector('[role="dialog"][aria-label="Pull request"]') !== null,
    );
    const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!;
    // Still on the task, with the pull request in the address.
    expect(location.pathname).toBe("/tasks/s1");
    expect(new URLSearchParams(location.search).get("pull")).toBe("acme/api/412");
    await until(() => text(dialog).includes("Adds the PDF export."));
    expect(getPullRequest).toHaveBeenCalledWith("api", 412);
    // It is the preview itself, not the GitHub page's side panel.
    expect(dialog.querySelector('aside[aria-label="Preview"]')).toBeNull();
    const whole = dialog.querySelector('a[aria-label="Open in the GitHub page"]');
    expect(whole?.getAttribute("href")).toBe("/github/pulls?preview=acme%2Fapi%2F412");
    expect(dialog.querySelector('a[aria-label="Open on GitHub"]')?.getAttribute("href")).toBe(
      "https://github.com/acme/api/pull/412",
    );
    // The cross goes back to the task as it was.
    dialog.querySelector<HTMLButtonElement>('button[aria-label="Close"]')!.click();
    await until(() => document.querySelector('[role="dialog"]') === null);
    expect(location.pathname + location.search).toBe("/tasks/s1");
  });

  it("lists every issue the task started from, the first one then the others, even of one repo", async () => {
    const started = (repo: string, number: number): WorkLink => ({
      session_id: "s1",
      repo_id: repo,
      kind: "issue",
      number,
      url: `https://github.com/acme/${repo}/issues/${number}`,
      title: `Issue ${repo} ${number}`,
      origin: "started_from",
      branch: null,
      linked_at: 1000,
    });
    const own = started("api", 401);
    const several = {
      ...detail,
      session: {
        ...session,
        issue: { repo_id: "api", number: 401, title: own.title, url: own.url },
      },
      links: [own, started("api", 402), started("infra", 7)],
    };
    const { host } = await mountApp("/tasks/s1", {
      sessions: [several.session],
      api: { ...api, getSession: () => Promise.resolve(several) },
    });
    const panel = host.querySelector('[aria-label="Task details"]')!;
    await until(() => text(panel).includes("Issue infra 7"));
    const shown = text(panel);
    expect(shown).toContain("#401");
    expect(shown.indexOf("Issue api 401")).toBeLessThan(shown.indexOf("Issue api 402"));
    expect(shown.indexOf("Issue api 402")).toBeLessThan(shown.indexOf("Issue infra 7"));
    expect(shown).not.toContain("No issue linked to this task");
    // The first issue is listed once, though its link is among the links.
    expect(shown.split("Issue api 401")).toHaveLength(2);
  });

  it("lists an issue the task created, apart from the one it started from", async () => {
    const issue = (number: number, origin: WorkLink["origin"]): WorkLink => ({
      session_id: "s1",
      repo_id: "api",
      kind: "issue",
      number,
      url: `https://github.com/acme/api/issues/${number}`,
      title: number === 7 ? "Flaky export test" : "Export invoices",
      origin,
      branch: null,
      linked_at: 1000,
    });
    const made = {
      ...detail,
      session: {
        ...session,
        issue: {
          repo_id: "api",
          number: 401,
          title: "Export invoices",
          url: "https://github.com/acme/api/issues/401",
        },
      },
      links: [issue(401, "started_from"), issue(7, "opened")],
    };
    const { host } = await mountApp("/tasks/s1", {
      sessions: [made.session],
      api: { ...api, getSession: () => Promise.resolve(made) },
    });
    const panel = host.querySelector('[aria-label="Task details"]')!;
    await until(() => text(panel).includes("Flaky export test"));
    const shown = text(panel);
    expect(shown).toContain("started from");
    expect(shown).toContain("created here");
    expect(shown.indexOf("started from")).toBeLessThan(shown.indexOf("created here"));
    expect(shown).not.toContain("No issue linked to this task");
  });

  it("puts the editor buttons on each pull request, for the worktree of its own session", async () => {
    const child = makeSession("s2", 1000, { title: "Coder", status: "running" });
    const linked = (session_id: string) => ({
      session_id,
      title: session_id,
      status: "running" as const,
      origin: "opened" as const,
    });
    const details = {
      s1: {
        ...detail,
        repos: [
          makeSessionRepo("r1", { repo_id: "api", name: "api", path: "/code/api/.worktrees/s1" }),
          makeSessionRepo("r2", { repo_id: "infra", name: "infra", path: "/code/infra/.wt/s1" }),
        ],
      },
      s2: makeDetail(child, [
        makeSessionRepo("r3", { repo_id: "api", name: "api", path: "/code/api/.worktrees/s2" }),
      ]),
    };
    const { host } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: {
        ...api,
        getSession: (id: string) => Promise.resolve(details[id as "s1" | "s2"]),
        sessionPullRequests: () =>
          Promise.resolve([
            makeWorkPull("api", 412, { sessions: [linked("s1")] }),
            makeWorkPull("api", 413, { sessions: [linked("s2")] }),
          ]),
      },
    });
    const panel = host.querySelector('[aria-label="Task details"]')!;
    const zed = (scope: Element) => scope.querySelector('a[aria-label="Open in Zed"]');
    await until(() => zed(panel.querySelector('[data-pull="413"]')!) !== null);
    const hrefOf = (pull: number) =>
      decodeURIComponent(
        zed(panel.querySelector(`[data-pull="${pull}"]`)!)?.getAttribute("href") ?? "",
      );
    expect(hrefOf(412)).toContain("/code/api/.worktrees/s1");
    expect(hrefOf(413)).toContain("/code/api/.worktrees/s2");
    // The buttons are beside the pull request's link, never in it.
    expect(panel.querySelector('[data-pull="412"] a a')).toBeNull();
    // Three in all: two pull requests, and the repo without one, which opens the task's worktree.
    expect(panel.querySelectorAll('[aria-label="Open in Zed"]')).toHaveLength(3);
    const infra = [...panel.querySelectorAll('a[aria-label="Open in Zed"]')].at(-1);
    expect(decodeURIComponent(infra?.getAttribute("href") ?? "")).toContain("/code/infra/.wt/s1");
  });

  const panelOf = (host: HTMLElement) => host.querySelector('[aria-label="Task details"]')!;
  const box = (host: HTMLElement, label: string) =>
    [...panelOf(host).querySelectorAll<HTMLInputElement>('input[type="checkbox"]')].find(
      (one) => one.closest("label")?.textContent?.trim() === label,
    )!;
  // The fold is remembered by the browser, so a second mount may find it open already.
  const openOptions = async (host: HTMLElement) => {
    const head = () =>
      panelOf(host).querySelector<HTMLButtonElement>('section[aria-label="Options"] button');
    await until(() => head() !== null);
    if (head()!.getAttribute("aria-expanded") === "false") head()!.click();
  };

  it("has one Options section, first and folded for a user who never touched it", async () => {
    const { host } = await mountApp("/tasks/s1", { sessions: [session], api });
    await until(() => text(panelOf(host)).includes("Options"));
    const sections = [...panelOf(host).querySelectorAll("section")].map((one) =>
      one.getAttribute("aria-label"),
    );
    expect(sections[0]).toBe("Options");
    expect(sections).not.toContain("Usage limit");
    expect(sections).not.toContain("Advisor");
    const options = panelOf(host).querySelector('section[aria-label="Options"]')!;
    expect(options.querySelector("button")!.getAttribute("aria-expanded")).toBe("false");
    expect(options.querySelector('input[type="checkbox"]')).toBeNull();
  });

  it("shows the usage-limit option of the task as a check box and changes it", async () => {
    const setAutoResume = vi.fn(() => Promise.resolve());
    const { host } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: { ...api, setAutoResume },
    });
    await openOptions(host);
    await until(() => box(host, "Continue when usage is back") !== undefined);
    expect(box(host, "Continue when usage is back").checked).toBe(true);
    box(host, "Continue when usage is back").click();
    await until(() => setAutoResume.mock.calls.length === 1);
    expect(setAutoResume).toHaveBeenCalledWith("s1", false);
  });

  it("shows the advisor option of the task, off by default, and changes it", async () => {
    const setAdvisor = vi.fn(() => Promise.resolve());
    const { host } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: { ...api, setAdvisor },
    });
    await openOptions(host);
    await until(() => box(host, "Advisor for the main agent") !== undefined);
    expect(box(host, "Advisor for the main agent").checked).toBe(false);
    // Where the change is made, it says when it applies.
    expect(text(panelOf(host))).toContain("applies from the main agent's next start");
    box(host, "Advisor for the main agent").click();
    await until(() => setAdvisor.mock.calls.length === 1);
    expect(setAdvisor).toHaveBeenCalledWith("s1", true);
  });

  it("offers no advisor option on a child session, and says when the server turns it off", async () => {
    const child = makeSession("s2", 1000, { parent_session_id: "s1", root_session_id: "s1" });
    const { host } = await mountApp("/tasks/s2", {
      sessions: [session, child],
      api: { ...api, getSession: () => Promise.resolve(makeDetail(child)) },
    });
    await openOptions(host);
    await until(() => box(host, "Continue when usage is back") !== undefined);
    expect(text(panelOf(host))).not.toContain("Advisor");

    const off = await mountApp("/tasks/s1", {
      sessions: [session],
      api: {
        ...api,
        health: () =>
          Promise.resolve(
            makeHealth({ advisor_problem: "CLAUDE_CODE_DISABLE_ADVISOR_TOOL=1 is set" }),
          ),
      },
    });
    await openOptions(off.host);
    await until(() =>
      text(panelOf(off.host)).includes("Unavailable: CLAUDE_CODE_DISABLE_ADVISOR_TOOL=1"),
    );
    expect(box(off.host, "Advisor for the main agent").disabled).toBe(true);
  });

  it("folds a section", async () => {
    const { host } = await mountApp("/tasks/s1", { sessions: [session], api });
    await until(() => text(host).includes("Plan"));
    const steps = host.querySelector<HTMLButtonElement>('section[aria-label="Steps"] button')!;
    steps.click();
    await until(() => !text(host.querySelector('section[aria-label="Steps"]')!).includes("Plan"));
  });

  it("has no right panel on a phone", async () => {
    const { host } = await mountApp("/tasks/s1", { sessions: [session], api, width: PHONE });
    await until(() => text(host).includes("agent"));
    expect(host.querySelector('[aria-label="Task details"]')).toBeNull();
  });
});
