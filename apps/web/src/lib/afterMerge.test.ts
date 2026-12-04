import { describe, expect, it } from "vite-plus/test";
import type { WorktreeInfo } from "@calin/client/gen/WorktreeInfo";
import { makePullRequest } from "../test/fakes";
import { afterMergeOffer, allMergedOrClosed } from "./afterMerge";

const merged = { state: "merged" } as const;
const open = { state: "open" } as const;

function tree(change: Partial<WorktreeInfo> = {}): WorktreeInfo {
  return {
    session_id: "s1",
    session_title: "Fix",
    session_status: "review",
    last_activity: 1,
    session_repo_id: "r1",
    repo_id: "api",
    repo_name: "api",
    branch: "calin/fix",
    path: "/code/api/.worktrees/fix-s1",
    size_bytes: 1,
    uncommitted: 0,
    unpushed: 0,
    upstream: true,
    pull_requests: [makePullRequest("r1", 5, { state: "merged" })],
    ...change,
  };
}

const session = (change: object = {}) => ({
  id: "s1",
  status: "review" as const,
  archived: false,
  pull_requests: [merged],
  ...change,
});

describe("the after-merge offer", () => {
  it("needs every pull request merged or closed, one merged at least", () => {
    expect(allMergedOrClosed([merged, { state: "closed" }])).toBe(true);
    expect(allMergedOrClosed([merged, open])).toBe(false);
    expect(allMergedOrClosed([{ state: "closed" }])).toBe(false);
    expect(allMergedOrClosed([])).toBe(false);
    // A linked pull request still open, as the worktree lists it, holds the offer back.
    const linkedOpen = tree({ pull_requests: [makePullRequest("r1", 6, { state: "open" })] });
    expect(afterMergeOffer(session(), [linkedOpen], new Set())).toBeUndefined();
  });

  it("ticks both when the worktrees are safe and the session is over", () => {
    const offer = afterMergeOffer(session(), [tree(), tree({ session_id: "s2" })], new Set());
    expect(offer?.worktrees.map((one) => one.session_id)).toEqual(["s1"]);
    expect(offer?.deleteWorktrees).toEqual({ offered: true, ticked: true });
    expect(offer?.archive).toEqual({ offered: true, ticked: true });
  });

  it("leaves a choice unticked with why when it is not safe", () => {
    const dirty = afterMergeOffer(session(), [tree({ uncommitted: 2 })], new Set());
    expect(dirty?.deleteWorktrees).toEqual({
      offered: true,
      ticked: false,
      why: "It holds 2 uncommitted files.",
    });
    expect(dirty?.archive.ticked).toBe(true);
    const running = afterMergeOffer(session({ status: "running" }), [tree()], new Set());
    expect(running?.deleteWorktrees.ticked).toBe(false);
    expect(running?.archive).toEqual({
      offered: true,
      ticked: false,
      why: "The session is still at work.",
    });
  });

  it("offers nothing dismissed, and nothing when nothing is left to do", () => {
    expect(afterMergeOffer(session(), [tree()], new Set(["s1"]))).toBeUndefined();
    expect(afterMergeOffer(session({ archived: true }), [], new Set())).toBeUndefined();
    const onlyArchive = afterMergeOffer(session(), [], new Set());
    expect(onlyArchive?.deleteWorktrees.offered).toBe(false);
    expect(onlyArchive?.archive.offered).toBe(true);
  });
});

describe("right after a merge from Calin", () => {
  it("counts the pull request just merged as merged before the poll sees it", () => {
    const stillOpen = session({ pull_requests: [{ state: "open", repo_id: "api", number: 5 }] });
    const linked = tree({ pull_requests: [makePullRequest("r1", 5, { state: "open" })] });
    expect(afterMergeOffer(stillOpen, [linked], new Set())).toBeUndefined();
    const now = { repo_id: "api", number: 5, url: "https://github.com/acme/r1/pull/5" };
    expect(afterMergeOffer(stillOpen, [linked], new Set(), now)?.archive.ticked).toBe(true);
  });
});
