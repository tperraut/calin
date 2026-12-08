import {
  makeCiCheck,
  makeCiRun,
  makeLinkedSession,
  makeWorkIssue,
  makeWorkPull,
} from "@calin/client/testing/work";
import { describe, expect, it } from "vite-plus/test";
import type { SortKeys } from "../../ui/sort";
import {
  agoOf,
  checksSignature,
  DEFAULT_VIEW,
  narrow,
  parseView,
  type ListView,
  type Listed,
  failedRunsOf,
  failingName,
  firstTask,
  linkedPulls,
  ownerRepoOf,
  parsePreview,
  previewParam,
  safeUrl,
  shortRepo,
} from "./model";

describe("the preview address", () => {
  it("writes a repo and a number and reads them back", () => {
    expect(previewParam("acme/api", 412)).toBe("acme/api/412");
    expect(parsePreview("acme/api/412")).toEqual({ repoKey: "acme/api", number: 412 });
    expect(parsePreview("01M9ABC/7")).toEqual({ repoKey: "01M9ABC", number: 7 });
  });

  it.each(["", "acme/api", "acme/api/x", "acme/api/0", "/7", "acme/api/12345678901"])(
    "reads %j as no preview",
    (text) => {
      expect(parsePreview(text)).toBeUndefined();
    },
  );
});

describe("links from outside", () => {
  it("keeps web addresses only", () => {
    expect(safeUrl("https://github.com/a/b")).toBe("https://github.com/a/b");
    expect(safeUrl("javascript:alert(1)")).toBeUndefined();
    expect(safeUrl(null)).toBeUndefined();
  });

  it("finds owner/repo in a github.com link only", () => {
    expect(ownerRepoOf("https://github.com/acme/api/issues/4")).toBe("acme/api");
    expect(ownerRepoOf("https://example.invalid/api/issues/4")).toBeUndefined();
    expect(ownerRepoOf("nonsense")).toBeUndefined();
    expect(shortRepo("acme/api")).toBe("api");
    expect(shortRepo("01M9")).toBe("01M9");
  });
});

describe("what ties an issue to pull requests", () => {
  it("is a task they share", () => {
    const shared = makeLinkedSession("t1");
    const issue = makeWorkIssue("api", 3, {}, [shared]);
    const mine = makeWorkPull("api", 1, { sessions: [shared] });
    const other = makeWorkPull("api", 2, { sessions: [makeLinkedSession("t2")] });
    const none = makeWorkPull("api", 3);
    expect(linkedPulls(issue, "acme/api", [mine, other, none])).toEqual([mine]);
    expect(linkedPulls(makeWorkIssue("api", 4), "acme/api", [mine])).toEqual([]);
  });

  it("is also what the pull request says it refers to, in that repository and no other", () => {
    const issue = makeWorkIssue("api", 3);
    const refers = makeWorkPull("web", 1, { issues: [{ repository: "Acme/API", number: 3 }] });
    const elsewhere = makeWorkPull("web", 2, { issues: [{ repository: "acme/web", number: 3 }] });
    const another = makeWorkPull("web", 4, { issues: [{ repository: "acme/api", number: 4 }] });
    const none = makeWorkPull("web", 5);
    expect(linkedPulls(issue, "acme/api", [refers, elsewhere, another, none])).toEqual([refers]);
  });

  it("lists a pull request once when a task and a reference both tie it", () => {
    const shared = makeLinkedSession("t1");
    const issue = makeWorkIssue("api", 3, {}, [shared]);
    const both = makeWorkPull("api", 1, {
      sessions: [shared],
      issues: [{ repository: "acme/api", number: 3 }],
    });
    expect(linkedPulls(issue, "acme/api", [both])).toEqual([both]);
  });

  it("names the first task of an item, and how many others", () => {
    expect(firstTask([])).toBeUndefined();
    const [a, b] = [makeLinkedSession("a"), makeLinkedSession("b")];
    expect(firstTask([a, b])).toEqual({ session: a, more: 1 });
  });
});

describe("CI", () => {
  it("names the first failing check", () => {
    const checks = [
      makeCiCheck("lint"),
      makeCiCheck("e2e", "failure"),
      makeCiCheck("unit", "failure"),
    ];
    expect(failingName(checks)).toBe("e2e");
    expect(failingName([makeCiCheck("lint")])).toBeUndefined();
  });

  it("changes its signature when a check changes", () => {
    const before = [makeCiCheck("e2e", "failure")];
    const after = [makeCiCheck("e2e", "in_progress")];
    expect(checksSignature(before)).not.toBe(checksSignature(after));
    expect(checksSignature(before)).toBe(checksSignature([makeCiCheck("e2e", "failure")]));
  });

  it("re-runs the failed runs of this pull request in this repo only", () => {
    const pull = makeWorkPull("api", 7, { branch: "fix/7", base: "main" });
    const runs = [
      makeCiRun("api", 1),
      makeCiRun("api", 2, { state: "success" }),
      makeCiRun("web", 3),
      makeCiRun("api", 4, { branch: "other", pull_request: 7 }),
      makeCiRun("api", 5, { branch: "other" }),
      makeCiRun("api", 6, { event: "schedule" }),
      makeCiRun("api", 8, { pull_request: 9 }),
    ];
    expect(failedRunsOf(runs, pull).map((run) => run.id)).toEqual([1, 4]);
    expect(failedRunsOf(runs, { ...pull, branch: null }).map((run) => run.id)).toEqual([4]);
  });

  it("never re-runs a run of the base branch, whatever the pull request's branch is called", () => {
    const fork = makeWorkPull("api", 7, { branch: "main", base: "main" });
    const runs = [
      makeCiRun("api", 1, { branch: "main", event: "push" }),
      makeCiRun("api", 2, { branch: "main" }),
    ];
    expect(failedRunsOf(runs, fork)).toEqual([]);
  });
});

describe("how long ago", () => {
  const now = Date.UTC(2026, 11, 4, 12);
  it.each([
    [0, "just now"],
    [5 * 60_000, "5 min ago"],
    [3 * 3_600_000, "3 h ago"],
    [2 * 86_400_000, "2 d ago"],
    [40 * 86_400_000, "2026-10-25"],
  ])("says %d ms as %s", (age, text) => {
    expect(agoOf(now - age, now)).toBe(text);
  });
});

describe("narrowing a list", () => {
  const item = (patch: Partial<Listed>): Listed => ({ updated_at: 1000, ...patch });
  const named = (name: string, patch: Partial<Listed>) => ({ name, ...item(patch) });
  const names = (list: { name: string }[]) => list.map((one) => one.name);
  // The All view unless a test asks for Mine: most checks here are about the order of a whole list.
  const view = (patch: Partial<ListView> = {}): ListView => ({ mine: false, ...patch });
  const list = [
    named("a", { author: "Me", created_at: 10, updated_at: 500 }),
    named("b", { author: "other", assignees: ["me"], created_at: 30, updated_at: 100 }),
    named("c", { author: "other", created_at: 20, updated_at: 900 }),
    named("d", { author: null, updated_at: 700 }),
  ];

  it("keeps mine in the default view, and everything in All, most recently updated first", () => {
    expect(DEFAULT_VIEW.mine).toBe(true);
    expect(names(narrow(list, DEFAULT_VIEW, "me", (one) => one))).toEqual(["a", "b"]);
    expect(names(narrow(list, view({ mine: false }), "me", (one) => one))).toEqual([
      "c",
      "d",
      "a",
      "b",
    ]);
  });

  it("keeps everything while nobody is known to be me", () => {
    expect(names(narrow(list, DEFAULT_VIEW, undefined, (one) => one))).toEqual([
      "c",
      "d",
      "a",
      "b",
    ]);
  });

  it("keeps what I wrote or what is assigned to me, ignoring the case of a login", () => {
    expect(names(narrow(list, view({ mine: true }), "ME", (one) => one))).toEqual(["a", "b"]);
  });

  type Row = (typeof list)[number];
  const keys: SortKeys<Row> = {
    Created: (one) => one.created_at,
    Name: (one) => one.name,
  };
  const by = (column: string, direction: "asc" | "desc") =>
    names(narrow(list, view({ sort: { column, direction } }), "me", (one) => one, keys));

  // How a column orders is `sorted`'s job (ui/sort.test.ts); here only that the view's sort reaches it.
  it("orders by the column of the view, and keeps the filter", () => {
    expect(by("Created", "desc")).toEqual(["b", "c", "a", "d"]);
    expect(
      names(
        narrow(
          list,
          view({ mine: true, sort: { column: "Name", direction: "desc" } }),
          "me",
          (one) => one,
          keys,
        ),
      ),
    ).toEqual(["b", "a"]);
  });

  it("falls back to the most recently updated first for a column it does not know", () => {
    expect(by("Gone", "asc")).toEqual(["c", "d", "a", "b"]);
  });

  it("does not change the list it is given, and keeps the server's order for equal dates", () => {
    const same = [named("x", {}), named("y", {}), named("z", {})];
    const before = [...same];
    expect(names(narrow(same, DEFAULT_VIEW, undefined, (one) => one))).toEqual(["x", "y", "z"]);
    expect(same).toEqual(before);
  });

  it("reads a stored view field by field and falls back to the default", () => {
    const sort = { column: "Created", direction: "asc" };
    expect(parseView({ mine: true, label: "ui", sort })).toEqual({ mine: true, sort });
    // All stays only where the user chose it: an older build kept `mine: false` unasked.
    expect(parseView({ mine: false })).toEqual(DEFAULT_VIEW);
    expect(parseView({ mine: false, picked: true })).toEqual({ mine: false, picked: true });
    // A view an earlier build kept: its sort was a word.
    expect(parseView({ mine: "yes", sort: "created-asc" })).toEqual(DEFAULT_VIEW);
    expect(parseView({ sort: { column: 3, direction: "up" } })).toEqual(DEFAULT_VIEW);
    expect(parseView(null)).toEqual(DEFAULT_VIEW);
  });
});
