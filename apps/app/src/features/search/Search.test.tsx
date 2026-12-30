import { makeSession } from "@calin/client/testing/fixtures";
import { makeWorkIssue, makeWorkPull } from "@calin/client/testing/work";
import { flush } from "solid-js";
import { describe, expect, it } from "vite-plus/test";
import { SHORTCUTS } from "../../app/keys";
import { mountApp, PHONE, until } from "../../test/app";
import { find, settle } from "../../test/render";
import {
  actionResults,
  issueResults,
  pullResults,
  search,
  taskResults,
  type Result,
} from "./model";

const sessions = [
  makeSession("s1", 1000, { title: "Export invoices as PDF", status: "waiting", updated_at: 5 }),
  makeSession("s2", 1000, { title: "Nightly dependency check", status: "running", updated_at: 9 }),
  makeSession("s3", 1000, { title: "Old report", status: "done", updated_at: 99, archived: true }),
  makeSession("c1", 1000, { title: "A child", parent_session_id: "s1", root_session_id: "s1" }),
];
const names = {
  repoKey: (item: { repo_id: string }) => `acme/${item.repo_id}`,
  repoName: (item: { repo_id: string }) => item.repo_id,
};
const everything = (): Result[] => [
  ...taskResults(sessions),
  ...pullResults([makeWorkPull("api", 412, { title: "Export invoices as PDF" })], names),
  ...issueResults(
    [makeWorkIssue("web", 85, { title: "Search takes 4 s", labels: ["performance"] })],
    names,
  ),
  ...actionResults(SHORTCUTS),
];

describe("search", () => {
  it("lists tasks, not their agents, newest activity first and the archived last", () => {
    expect(taskResults(sessions).map((result) => result.label)).toEqual([
      "Nightly dependency check",
      "Export invoices as PDF",
      "Old report",
    ]);
  });

  it("finds a result when every word is in it, in any order", () => {
    const labels = (query: string) => search(query, everything()).map((result) => result.label);
    expect(labels("pdf export")).toEqual(["Export invoices as PDF", "Export invoices as PDF #412"]);
    expect(labels("#85")).toEqual(["Search takes 4 s #85"]);
    expect(labels("performance")).toEqual(["Search takes 4 s #85"]);
    expect(labels("zzz")).toEqual([]);
  });

  it("opens the address of what it found", () => {
    const to = (query: string) => search(query, everything())[0]?.to;
    expect(to("nightly")).toBe("/tasks/s2");
    expect(to("#412")).toBe("/github/pulls?preview=acme%2Fapi%2F412");
    expect(to("#85")).toBe("/github/issues?preview=acme%2Fweb%2F85");
    expect(to("settings doctor")).toBe("/settings/doctor");
  });

  it("lists the latest tasks and the actions before anything is typed", () => {
    const groups = search("", everything()).map((result) => result.group);
    expect(groups.slice(0, 3)).toEqual(["Task", "Task", "Task"]);
    expect(groups).toContain("Action");
    expect(groups).not.toContain("Issue");
  });

  it("lists the home terminal as an action with its keys", () => {
    expect(search("home terminal", everything())[0]).toMatchObject({
      group: "Action",
      label: "Home terminal",
      keys: "ALT H",
      to: "/terminal",
    });
  });

  it("puts a title that starts with the query first, and shows the keys of New task", () => {
    const first = search("new", everything())[0];
    expect(first).toMatchObject({ label: "New task", keys: "CTRL J" });
  });
});

const api = {
  listWorkPullRequests: () =>
    Promise.resolve({
      items: [makeWorkPull("api", 412, { title: "Add the PDF button" })],
      problems: [],
      updated_at: 1,
    }),
  listWorkIssues: () => Promise.resolve({ items: [], problems: [], updated_at: 1 }),
  listRepos: () => Promise.resolve([]),
};

const type = async (input: HTMLInputElement, text: string) => {
  input.value = text;
  input.dispatchEvent(new Event("input", { bubbles: true }));
  flush();
  await settle();
};
const press = async (input: HTMLInputElement, key: string) => {
  input.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true }));
  flush();
  await settle();
};

describe("the search page", () => {
  it("filters as the user types, moves with the arrows and opens the chosen result on Enter", async () => {
    const { host } = await mountApp("/search", { sessions, api });
    const input = find<HTMLInputElement>(host, 'input[role="combobox"]');
    await until(() => host.querySelectorAll('[role="option"]').length > 3);
    await type(input, "pdf");
    await until(() => host.querySelectorAll('[role="option"]').length === 2);
    const options = () => [...host.querySelectorAll('[role="option"]')];
    expect(options()[0]?.getAttribute("aria-selected")).toBe("true");
    await press(input, "ArrowDown");
    expect(options()[1]?.getAttribute("aria-selected")).toBe("true");
    expect(options()[1]?.textContent).toContain("Add the PDF button #412");
    await press(input, "Enter");
    await until(() => window.location.pathname === "/github/pulls");
    expect(window.location.search).toBe("?preview=acme%2Fapi%2F412");
  });

  it("says when nothing matches, on a phone too", async () => {
    const { host } = await mountApp("/search", { sessions, api, width: PHONE });
    const input = find<HTMLInputElement>(host, 'input[role="combobox"]');
    await type(input, "nothing like this");
    expect(host.textContent).toContain("No result.");
  });

  it("looks through every issue, which the lists read only while someone needs them", async () => {
    const asked: unknown[] = [];
    const listWorkIssues: typeof api.listWorkIssues = (query?: unknown) => {
      asked.push(query);
      return api.listWorkIssues();
    };
    await mountApp("/search", { sessions, api: { ...api, listWorkIssues } });
    await until(() => asked.includes(undefined));
  });

  it("is opened by the magnifier at the head of the left panel, named with its key", async () => {
    const { host } = await mountApp("/", { sessions, api });
    const link = find(host, 'header a[aria-label="Search"]');
    expect(link.getAttribute("href")).toBe("/search");
  });
});
