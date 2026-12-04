import {
  makeCiCheck,
  makeCiRun,
  makeLinkedSession,
  makeWorkIssue,
  makeWorkPull,
} from "@calin/client/testing/work";
import { describe, expect, it } from "vite-plus/test";
import {
  agoOf,
  checksSignature,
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
    expect(linkedPulls(issue, [mine, other, none])).toEqual([mine]);
    expect(linkedPulls(makeWorkIssue("api", 4), [mine])).toEqual([]);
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
