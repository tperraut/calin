import { HttpError } from "@calin/client/api/http";
import { makeSession } from "@calin/client/testing/fixtures";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE } from "../../test/app";
import { find, settle } from "../../test/render";
import { clickHeader, expectSortCycle } from "../../test/sorting";

const sessions = () => [
  makeSession("a", 1000, {
    title: "Faster invoice list",
    status: "done",
    archived: true,
    updated_at: 9,
    attached_repos: [{ id: "r1", repo_id: "api", name: "api", mode: "write", primary: true }],
    pull_requests: [
      { repo_id: "api", number: 409, state: "merged", checks: "passing", review: "none" },
    ],
  }),
  makeSession("b", 1000, {
    title: "Why do exports time out?",
    status: "done",
    archived: true,
    updated_at: 5,
  }),
  makeSession("c", 1000, { title: "Still current", status: "running" }),
  makeSession("d", 1000, {
    title: "An agent's own session",
    status: "done",
    archived: true,
    parent_session_id: "a",
    root_session_id: "a",
  }),
];

const rows = (host: HTMLElement) => [...host.querySelectorAll('[role="row"]')].slice(1);
const unarchive = (row: Element) =>
  [...row.querySelectorAll("button")].find((button) =>
    button.textContent?.startsWith("Unarchive"),
  ) as HTMLButtonElement;

describe("the archived page", () => {
  it("lists the archived tasks, newest first, with their repos and pull requests", async () => {
    const { host } = await mountApp("/archived", { sessions: sessions() });
    expect(find(host, "main").textContent).toContain("2 archived");
    expect(rows(host).map((row) => row.querySelector("a")?.textContent)).toEqual([
      "Faster invoice list",
      "Why do exports time out?",
    ]);
    const first = rows(host)[0] as HTMLElement;
    expect(first.textContent).toContain("api");
    expect(first.textContent).toContain("api #409 · Merged");
    expect(rows(host)[1]?.textContent).toContain("No pull request");
    expect(find(first, "a").getAttribute("href")).toBe("/tasks/a");
  });

  it("sorts by a header: ascending, descending, then the newest-first order again", async () => {
    const archived = (id: string, title: string, updated_at: number) =>
      makeSession(id, 1000, { title, status: "done", archived: true, updated_at });
    const { host } = await mountApp("/archived", {
      sessions: [archived("x", "Bravo", 9), archived("y", "Charlie", 5), archived("z", "Alpha", 1)],
    });
    const titles = () => rows(host).map((row) => row.querySelector("a")?.textContent ?? "");
    await expectSortCycle(
      host,
      "Task",
      titles,
      ["Alpha", "Bravo", "Charlie"],
      ["Charlie", "Bravo", "Alpha"],
    );
    // Descending by last activity is the default order, so only the ascending click shows.
    await clickHeader(host, "Last activity");
    expect(titles()).toEqual(["Alpha", "Charlie", "Bravo"]);
  });

  it("unarchives through the server and keeps the row, greyed, until the page is left", async () => {
    const setArchived = vi.fn(() => Promise.resolve());
    const { host } = await mountApp("/archived", { sessions: sessions(), api: { setArchived } });
    unarchive(rows(host)[0] as Element).click();
    await settle();
    expect(setArchived).toHaveBeenCalledWith("a", false);
    const row = rows(host)[0] as HTMLElement;
    expect(unarchive(row).textContent).toBe("Unarchived");
    expect(unarchive(row).disabled).toBe(true);
    expect(find(host, "main").textContent).toContain("1 archived");
  });

  it("says why a task could not be unarchived, quoting the server", async () => {
    const setArchived = () =>
      Promise.reject(new HttpError(403, "this browser is not paired with Calin", true));
    const { host } = await mountApp("/archived", { sessions: sessions(), api: { setArchived } });
    unarchive(rows(host)[0] as Element).click();
    await settle();
    expect(find(host, '[role="alert"]').textContent).toBe(
      "Could not unarchive “Faster invoice list”: this browser is not paired with Calin How to pair this browser.",
    );
  });

  it("says when there is none", async () => {
    const { host } = await mountApp("/archived", { sessions: [] });
    expect(find(host, "main").textContent).toContain("No archived task.");
  });

  it("works on a phone: one column, a 44 px button, no table header", async () => {
    const { host } = await mountApp("/archived", { sessions: sessions(), width: PHONE });
    expect(unarchive(rows(host)[0] as Element).className).toContain("min-h-11");
    expect(find(host, '[role="row"]').className).toContain("hidden");
  });
});
