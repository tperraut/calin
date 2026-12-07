import { makeSession } from "@calin/client/testing/fixtures";
import { flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE } from "../../test/app";
import { find, settle } from "../../test/render";

const list = (host: HTMLElement) => find(host, 'section[aria-label="Current tasks"]');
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
    pull_requests: [{ number: 4, state: "open", checks: "passing", review: "none" }],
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
    const row = link.parentElement as HTMLElement;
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
    const row = link.parentElement as HTMLElement;
    expect(find(row, '[aria-label="Stopped"]').textContent).toBe("5 min ago");
    const working = find(list(host), 'a[href="/tasks/run"]').parentElement as HTMLElement;
    expect(working.querySelector('[aria-label="Stopped"]')).toBeNull();
  });

  it("pins a task through the server and moves it to Pinned", async () => {
    const setPinned = vi.fn(() => Promise.resolve());
    const { host } = await mountApp("/", { sessions: tasks(), api: { setPinned } });
    const row = find(list(host), 'a[href="/tasks/run"]').parentElement as HTMLElement;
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
    const row = find(list(host), 'a[href="/tasks/run"]').parentElement as HTMLElement;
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
    const row = find(list(host), 'a[href="/tasks/ask"]').parentElement as HTMLElement;
    find(row, 'button[aria-label="Archive"]').click();
    await settle();
    expect(setArchived).toHaveBeenCalledWith("ask", true);
    expect(list(host).querySelector('a[href="/tasks/ask"]')).toBeNull();
    expect(groupTitles(host)).toContain("Archived2");
  });

  it("says why a task could not be archived", async () => {
    const setArchived = () => Promise.reject(new Error("this browser is not paired"));
    const { host } = await mountApp("/", { sessions: tasks(), api: { setArchived } });
    const row = find(list(host), 'a[href="/tasks/ask"]').parentElement as HTMLElement;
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
    const row = find(list(host), 'a[href="/tasks/run"]').parentElement as HTMLElement;
    for (const button of row.querySelectorAll("button"))
      expect(button.className).toContain("min-h-11 min-w-11");
  });
});
