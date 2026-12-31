import { TOPIC_SESSIONS } from "@calin/client/api/socket";
import type { CleanupItem } from "@calin/client/gen/CleanupItem";
import type { CleanupRequest } from "@calin/client/gen/CleanupRequest";
import { makeCleanupContainer, makeCleanupItem, makeSession } from "@calin/client/testing/fixtures";
import { flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../../test/app";
import { find, settle } from "../../test/render";

const list = (host: HTMLElement) => find(host, 'section[aria-label="Current tasks"]');
function taskRow(host: HTMLElement, id: string) {
  const row = find(list(host), `a[href="/tasks/${id}"]`).parentElement;
  if (!row) throw new Error(`Missing row for task ${id}`);
  return row;
}

const groupTitles = (host: HTMLElement) =>
  [...list(host).querySelectorAll('[role="group"] > button')].map((button) => button.textContent);

const tasks = () => [
  makeSession("ask", 1000, { title: "Export invoices as PDF", status: "waiting", updated_at: 9 }),
  makeSession("run", 1000, {
    title: "Nightly dependency check",
    status: "running",
    updated_at: 8,
    attached_repos: [
      { id: "r1", repo_id: "api", name: "api", mode: "write", primary: true },
      { id: "r2", repo_id: "web", name: "web", mode: "write", primary: false },
    ],
    linked_pull_requests: [{ repo_id: "api", kind: "pull_request", number: 4 }],
  }),
  makeSession("old", 1000, { title: "Faster invoice list", status: "done", archived: true }),
];

describe("Current tasks", () => {
  it("groups the tasks, with the count of each group and a point on Needs you", async () => {
    const { host } = await mountApp("/", { sessions: tasks() });
    expect(find(list(host), "button").textContent).toContain("2");
    expect(groupTitles(host)).toEqual(["Needs you1", "In progress1", "Archived1"]);
    const needsYou = find(list(host), '[role="group"][aria-label="Needs you"] button');
    expect(find(needsYou, '[role="img"]').getAttribute("aria-label")).toBe(
      "Something waits for you",
    );
  });

  it("shows each task on two lines: state and title, then repos, pull requests, pin and archive", async () => {
    const { host } = await mountApp("/", { sessions: tasks() });
    const link = find(list(host), 'a[href="/tasks/run"]');
    expect(find(link, "svg").getAttribute("aria-label")).toBe("Working");
    const row = taskRow(host, "run");
    expect(find(row, 'button[aria-label="Repos"]').textContent).toBe("2");
    expect(find(row, 'button[aria-label="Pull requests"]').textContent).toBe("1");
    expect(find(row, 'button[aria-label="Pin to the top"]').getAttribute("aria-pressed")).toBe(
      "false",
    );
    expect(row.querySelector('button[aria-label="Archive"]')).not.toBeNull();
  });

  it("keeps a title on one line and says how long ago a task stopped, not for one that works", async () => {
    const stopped = Date.now() - 5 * 60 * 1000;
    const { host } = await mountApp("/", {
      sessions: [
        makeSession("ask", 1000, {
          title: "Export invoices",
          status: "waiting",
          updated_at: stopped,
        }),
        makeSession("run", 1000, {
          title: "Nightly check",
          status: "running",
          updated_at: stopped,
        }),
      ],
    });
    const link = find(list(host), 'a[href="/tasks/ask"]');
    expect(link.getAttribute("title")).toBe("Export invoices");
    expect(find(link, "span.truncate").textContent).toBe("Export invoices");
    const row = taskRow(host, "ask");
    expect(find(row, '[aria-label="Stopped"]').textContent).toBe("5 min ago");
    const working = taskRow(host, "run");
    expect(working.querySelector('[aria-label="Stopped"]')).toBeNull();
  });

  it("shows a task's active time beside its last stop, live from the server", async () => {
    vi.spyOn(Date, "now").mockReturnValue(Date.now());
    const stopped = Date.now() - 5 * 60 * 1000;
    const { host, socket } = await mountApp("/", {
      sessions: [
        makeSession("ask", 1000, {
          title: "Export invoices",
          status: "waiting",
          updated_at: Date.now(),
          active_time: { spent_ms: 125_000, running_since: null, stopped_at: stopped },
        }),
        makeSession("run", 1000, {
          title: "Nightly check",
          status: "review",
          active_time: { spent_ms: 0, running_since: Date.now() - 30_000 },
        }),
        makeSession("old", 1000, { title: "From an older server", status: "done" }),
      ],
    });
    const timeOf = (id: string) => taskRow(host, id).querySelector('[data-part="active-time"]');
    expect(timeOf("ask")?.textContent).toBe("2 min 5 s");
    expect(find(taskRow(host, "ask"), '[aria-label="Stopped"]').textContent).toBe("5 min ago");
    expect(timeOf("run")?.textContent).toBe("30 s");
    expect(taskRow(host, "run").querySelector('[aria-label="Stopped"]')).toBeNull();
    expect(timeOf("old")).toBeNull();
    socket.emit(TOPIC_SESSIONS, {
      op: "session_upserted",
      session: makeSession("run", 1000, {
        title: "Nightly check",
        status: "review",
        active_time: { spent_ms: 200_000, running_since: null },
      }),
    });
    flush();
    expect(timeOf("run")?.textContent).toBe("3 min 20 s");
  });

  it("pins a task through the server and moves it to Pinned", async () => {
    const setPinned = vi.fn(() => Promise.resolve());
    const { host } = await mountApp("/", { sessions: tasks(), api: { setPinned } });
    const row = taskRow(host, "run");
    find(row, 'button[aria-label="Pin to the top"]').click();
    await settle();
    expect(setPinned).toHaveBeenCalledWith("run", true);
    expect(groupTitles(host)).toEqual(["Pinned1", "Needs you1", "Archived1"]);
    const pinned = find(list(host), '[role="group"][aria-label="Pinned"]');
    find(pinned, 'button[aria-label="Unpin"]').click();
    await settle();
    expect(setPinned).toHaveBeenLastCalledWith("run", false);
  });

  it("says why a task could not be pinned", async () => {
    const setPinned = () => Promise.reject(new Error("not signed in"));
    const { host } = await mountApp("/", { sessions: tasks(), api: { setPinned } });
    const row = taskRow(host, "run");
    find(row, 'button[aria-label="Pin to the top"]').click();
    await settle();
    expect(find(list(host), '[role="alert"]').textContent).toBe(
      "Could not pin “Nightly dependency check”: not signed in",
    );
  });

  it("marks the open task", async () => {
    const { host } = await mountApp("/tasks/run", { sessions: tasks() });
    expect(find(list(host), 'a[aria-current="page"]').getAttribute("href")).toBe("/tasks/run");
  });

  it("archives a task through the server", async () => {
    const setArchived = vi.fn(() => Promise.resolve());
    const { host } = await mountApp("/", { sessions: tasks(), api: { setArchived } });
    const row = taskRow(host, "ask");
    find(row, 'button[aria-label="Archive"]').click();
    await settle();
    expect(setArchived).toHaveBeenCalledWith("ask", true);
    expect(list(host).querySelector('a[href="/tasks/ask"]')).toBeNull();
    expect(groupTitles(host)).toContain("Archived2");
  });

  describe("archiving a task whose work is merged", () => {
    const dialog = () => find(document.body, '[role="dialog"]');
    const button = (root: HTMLElement, name: string) =>
      [...root.querySelectorAll("button")].find((one) => one.textContent?.trim() === name);
    const merged = (patch: Partial<CleanupItem> = {}) => ({
      items: [makeCleanupItem({ session_id: "ask", ...patch })],
      skipped: [],
      all_merged: true,
    });
    const archiveAsk = async (host: HTMLElement) => {
      const row = taskRow(host, "ask");
      find(row, 'button[aria-label="Archive"]').click();
      await settle();
    };

    it("offers to clean up, names what goes, then archives and cleans exactly that", async () => {
      const calls: string[] = [];
      const cleanupPlan = vi.fn(() => Promise.resolve(merged()));
      const setArchived = vi.fn(() => {
        calls.push("archive");
        return Promise.resolve();
      });
      const cleanUp = vi.fn((body: CleanupRequest) => {
        calls.push("clean");
        return Promise.resolve({
          items: body.items.map((item) => ({
            ...item,
            worktree_removed: true,
            local_deleted: true,
            remote_deleted: false,
          })),
        });
      });
      const { host } = await mountApp("/", {
        sessions: tasks(),
        api: { cleanupPlan, setArchived, cleanUp },
      });
      await archiveAsk(host);
      expect(cleanupPlan).toHaveBeenCalledWith("ask");
      expect(setArchived).not.toHaveBeenCalled();
      expect(dialog().getAttribute("aria-label")).toBe(
        "Archive, and clean up 1 worktree and 1 branch?",
      );
      expect(dialog().textContent).toContain(
        "Deletes the branch calin/fix-abc123 on this machine (pull request #7 is merged).",
      );
      button(dialog(), "Archive and clean up")?.click();
      await settle();
      // The dialog does not wait for the work: a notice says when it ended.
      expect(document.body.querySelector('[role="dialog"]')).toBeNull();
      await until(
        () => document.body.querySelector('[data-part="toasts"] [role="status"]') !== null,
      );
      expect(calls).toEqual(["archive", "clean"]);
      expect(cleanUp).toHaveBeenCalledWith({
        scope: { scope: "task", session_id: "ask" },
        discard_unsaved: false,
        items: [
          {
            session_id: "ask",
            session_repo_id: "r1",
            branch: "calin/fix-abc123",
            worktree: true,
            local_tip: "a".repeat(40),
            uncommitted: 0,
            unsaved_commits: 0,
          },
        ],
        containers: [],
      });
      const notice = find(document.body, '[data-part="toasts"] [role="status"]');
      expect(notice.textContent).toContain(
        "Archived “Export invoices as PDF”. Cleaned up 1 worktree and 1 branch.",
      );
      find(notice, 'button[aria-label="Dismiss notification"]').click();
      await settle();
      expect(document.body.querySelector('[data-part="toasts"] [role="status"]')).toBeNull();
    });

    it("says in a notice that stays what was refused, and when the work failed", async () => {
      const refusing = vi.fn((body: CleanupRequest) =>
        Promise.resolve({
          items: body.items.map((item) => ({
            ...item,
            worktree_removed: true,
            local_deleted: false,
            remote_deleted: false,
            refused: "the branch moved",
          })),
        }),
      );
      const setArchived = vi.fn(() => Promise.resolve());
      const { host } = await mountApp("/", {
        sessions: tasks(),
        api: {
          cleanupPlan: () => Promise.resolve(merged()),
          setArchived,
          cleanUp: refusing,
        },
      });
      const alerts = () => [
        ...document.body.querySelectorAll('[data-part="toasts"] [role="alert"]'),
      ];
      // A task that could not be archived stays in the list, to be archived again.
      setArchived.mockImplementationOnce(() => Promise.reject(new Error("the server is gone")));
      await archiveAsk(host);
      button(dialog(), "Archive and clean up")?.click();
      await until(() => alerts().length === 1);
      expect(alerts()[0]?.textContent).toContain(
        "Could not archive and clean up “Export invoices as PDF”: the server is gone",
      );
      expect(refusing).not.toHaveBeenCalled();
      await archiveAsk(host);
      button(dialog(), "Archive and clean up")?.click();
      await until(() => alerts().length === 2);
      expect(alerts()[1]?.textContent).toContain("Archived “Export invoices as PDF”.");
      expect(alerts()[1]?.textContent).not.toContain("Cleaned up");
      expect(alerts()[1]?.textContent).toContain(
        "calin/fix-abc123: worktree deleted. Refused: the branch moved",
      );
    });

    const boxes = () => [...dialog().querySelectorAll<HTMLInputElement>('input[type="checkbox"]')];

    it("offers the containers of a merged task, none of them ticked", async () => {
      const cleanUp = vi.fn((_body: CleanupRequest) => Promise.resolve({ items: [] }));
      const containers = [
        makeCleanupContainer({ session_id: "ask" }),
        makeCleanupContainer({ id: "d".repeat(64), name: "cache", auto_remove: true }),
      ];
      const { host } = await mountApp("/", {
        sessions: tasks(),
        api: {
          cleanupPlan: () => Promise.resolve({ ...merged(), containers }),
          setArchived: () => Promise.resolve(),
          cleanUp,
        },
      });
      await archiveAsk(host);
      expect(boxes().map((box) => [box.getAttribute("aria-label"), box.checked])).toEqual([
        ["Remove the container shop-db-1", false],
        ["Remove the container cache", false],
      ]);
      expect(dialog().textContent).toContain("The data inside a removed container is lost.");
      expect(dialog().textContent).toContain("Its volumes are kept");
      expect(dialog().textContent).toContain("its anonymous volumes may be deleted with it");
      expect(dialog().getAttribute("aria-label")).toBe(
        "Archive, and clean up 1 worktree and 1 branch?",
      );
      boxes()[0]?.click();
      await settle();
      expect(dialog().getAttribute("aria-label")).toBe(
        "Archive, and clean up 1 worktree, 1 branch and 1 container?",
      );
      button(dialog(), "Archive and clean up")?.click();
      await until(() => cleanUp.mock.calls.length === 1);
      expect(cleanUp.mock.calls[0]?.[0].items).toHaveLength(1);
      expect(cleanUp.mock.calls[0]?.[0].containers).toEqual([
        { id: "c".repeat(64), engine: "podman", session_id: "ask" },
      ]);
    });

    it("offers only the containers of a task that is not merged", async () => {
      const cleanUp = vi.fn((_body: CleanupRequest) => Promise.resolve({ items: [] }));
      const setArchived = vi.fn(() => Promise.resolve());
      const unmerged = {
        ...merged({ merged: undefined, branch_kept: "not merged" }),
        all_merged: false,
        containers: [makeCleanupContainer({ session_id: "ask" })],
      };
      const { host } = await mountApp("/", {
        sessions: tasks(),
        api: { cleanupPlan: () => Promise.resolve(unmerged), setArchived, cleanUp },
      });
      await archiveAsk(host);
      expect(setArchived).not.toHaveBeenCalled();
      expect(dialog().getAttribute("aria-label")).toBe("Archive and clean up?");
      expect(dialog().textContent).not.toContain("worktree");
      expect(dialog().textContent).not.toContain("calin/fix-abc123");
      const confirm = () => button(dialog(), "Archive and clean up");
      expect(confirm()?.disabled).toBe(true);
      expect(button(dialog(), "Archive only")?.disabled).toBe(false);
      boxes()[0]?.click();
      await settle();
      boxes()[0]?.click();
      await settle();
      expect(confirm()?.disabled).toBe(true);
      boxes()[0]?.click();
      await settle();
      confirm()?.click();
      await until(() => cleanUp.mock.calls.length === 1);
      expect(cleanUp.mock.calls[0]?.[0]).toMatchObject({
        items: [],
        containers: [{ id: "c".repeat(64), engine: "podman", session_id: "ask" }],
      });
    });

    it("archives only, or not at all, as chosen", async () => {
      const setArchived = vi.fn(() => Promise.resolve());
      const cleanUp = vi.fn();
      const { host } = await mountApp("/", {
        sessions: tasks(),
        api: { cleanupPlan: () => Promise.resolve(merged()), setArchived, cleanUp },
      });
      await archiveAsk(host);
      button(dialog(), "Cancel")?.click();
      await settle();
      expect(document.body.querySelector('[role="dialog"]')).toBeNull();
      expect(setArchived).not.toHaveBeenCalled();
      await archiveAsk(host);
      button(dialog(), "Archive only")?.click();
      await until(() => setArchived.mock.calls.length === 1);
      expect(setArchived).toHaveBeenCalledWith("ask", true);
      expect(cleanUp).not.toHaveBeenCalled();
    });

    it("requires both choices for a mixed item, then archives and cleans with one confirmation", async () => {
      const cleanUp = vi.fn((_body: CleanupRequest) => Promise.resolve({ items: [] }));
      const setArchived = vi.fn(() => Promise.resolve());
      const { host } = await mountApp("/", {
        sessions: tasks(),
        api: {
          cleanupPlan: () => Promise.resolve(merged({ uncommitted: 2, unsaved_commits: 1 })),
          setArchived,
          cleanUp,
        },
      });
      await archiveAsk(host);
      expect(dialog().textContent).toContain("2 uncommitted files and 1 unpushed commit");
      const confirm = () => button(dialog(), "Archive and clean up");
      expect(confirm()?.disabled).toBe(true);
      expect(button(dialog(), "Archive only")?.disabled).toBe(false);
      expect(dialog().textContent).toContain("Nothing selected");
      const choices = dialog().querySelectorAll<HTMLInputElement>('input[type="checkbox"]');
      choices[0]?.click();
      await settle();
      expect(confirm()?.disabled).toBe(true);
      choices[1]?.click();
      await settle();
      expect(confirm()?.disabled).toBe(false);
      expect(setArchived).not.toHaveBeenCalled();
      expect(cleanUp).not.toHaveBeenCalled();
      confirm()?.click();
      await until(() => cleanUp.mock.calls.length === 1);
      expect(setArchived).toHaveBeenCalledWith("ask", true);
      expect(cleanUp.mock.calls[0]?.[0]).toMatchObject({
        scope: { scope: "task", session_id: "ask" },
        discard_unsaved: true,
        items: [{ uncommitted: 2, unsaved_commits: 1 }],
      });
    });

    it("archives at once when something is not merged", async () => {
      const setArchived = vi.fn(() => Promise.resolve());
      const notMerged = { ...merged(), all_merged: false };
      const { host } = await mountApp("/", {
        sessions: tasks(),
        api: { cleanupPlan: () => Promise.resolve(notMerged), setArchived },
      });
      await archiveAsk(host);
      expect(document.body.querySelector('[role="dialog"]')).toBeNull();
      expect(setArchived).toHaveBeenCalledWith("ask", true);
    });
  });

  it("says why a task could not be archived", async () => {
    const setArchived = () => Promise.reject(new Error("this browser is not paired"));
    const { host } = await mountApp("/", { sessions: tasks(), api: { setArchived } });
    const row = taskRow(host, "ask");
    find(row, 'button[aria-label="Archive"]').click();
    await settle();
    expect(find(list(host), '[role="alert"]').textContent).toBe(
      "Could not archive “Export invoices as PDF”: this browser is not paired",
    );
    expect(list(host).querySelector('a[href="/tasks/ask"]')).not.toBeNull();
  });

  it("keeps the archived folded at first, and unarchives one from there", async () => {
    const setArchived = vi.fn(() => Promise.resolve());
    const { host } = await mountApp("/", { sessions: tasks(), api: { setArchived } });
    const archived = find(list(host), '[role="group"][aria-label="Archived"]');
    expect(find(archived, "button").getAttribute("aria-expanded")).toBe("false");
    find(archived, "button").click();
    flush();
    expect(find(archived, 'a[href="/archived"]').textContent).toBe("All archived tasks");
    const unarchive = [...archived.querySelectorAll("button")].find(
      (button) => button.textContent === "Unarchive",
    );
    unarchive?.click();
    await settle();
    expect(setArchived).toHaveBeenCalledWith("old", false);
    expect(find(list(host), 'a[href="/tasks/old"]').textContent).toContain("Faster invoice list");
  });

  it("opens an archived task from its row without unarchiving it, and marks it while open", async () => {
    const setArchived = vi.fn(() => Promise.resolve());
    const { host } = await mountApp("/tasks/old", { sessions: tasks(), api: { setArchived } });
    const archived = find(list(host), '[role="group"][aria-label="Archived"]');
    find(archived, "button").click();
    flush();
    const link = find(archived, 'a[href^="/tasks/old"]');
    expect(link.textContent).toBe("Faster invoice list");
    expect(link.getAttribute("aria-current")).toBe("page");
    expect(setArchived).not.toHaveBeenCalled();
  });

  it("folds a group and remembers it in this browser", async () => {
    const { host } = await mountApp("/", { sessions: tasks() });
    find(list(host), '[role="group"][aria-label="In progress"] button').click();
    flush();
    expect(list(host).querySelector('a[href="/tasks/run"]')).toBeNull();
    expect(JSON.parse(localStorage.getItem("calin.app.ui.v1") ?? "{}").folded).toEqual({
      "tasks:in-progress": true,
    });
  });

  it("says when the list cannot be read", async () => {
    const { host } = await mountApp("/", {
      api: { listSessions: () => Promise.reject(new Error("Cannot reach the server")) },
    });
    expect(find(list(host), '[role="alert"]').textContent).toBe("Cannot reach the server");
  });

  it("offers to start a task when there is none", async () => {
    const { host } = await mountApp("/", { sessions: [] });
    expect(list(host).textContent).toContain("No task yet.");
    expect(find(list(host), 'a[href="/new"]').textContent).toBe("Start one");
  });

  it("gives every button of a row 44 px on a phone", async () => {
    const { host } = await mountApp("/", { sessions: tasks(), width: PHONE });
    const row = taskRow(host, "run");
    for (const button of row.querySelectorAll("button"))
      expect(button.className).toContain("min-h-11 min-w-11");
  });

  it("gives an archived task's link 44 px on a phone", async () => {
    const { host } = await mountApp("/", { sessions: tasks(), width: PHONE });
    const archived = find(list(host), '[role="group"][aria-label="Archived"]');
    find(archived, "button").click();
    flush();
    expect(find(archived, 'a[href^="/tasks/old"]').className).toContain("min-h-11");
  });
});
