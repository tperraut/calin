import { describe, expect, it } from "vite-plus/test";
import type { WorktreeInfo } from "@calin/client/gen/WorktreeInfo";
import { makePullRequest } from "../test/fakes";
import {
  isSafe,
  sizesPending,
  unsavedWords,
  viewWorktrees,
  worktreeKey,
  worktreeRepos,
  worktreeSize,
} from "./worktrees";

function worktree(id: string, change: Partial<WorktreeInfo> = {}): WorktreeInfo {
  return {
    session_id: `s-${id}`,
    session_title: `Session ${id}`,
    session_status: "done",
    last_activity: 1000,
    session_repo_id: `r-${id}`,
    repo_id: "api",
    repo_name: "api",
    branch: `calin/${id}`,
    path: `/data/sessions/s-${id}/work/api`,
    size_bytes: 10,
    uncommitted: 0,
    unpushed: 0,
    upstream: true,
    pull_requests: [makePullRequest(`r-${id}`, 1, { state: "merged" })],
    ...change,
  };
}

describe("worktrees", () => {
  it("are safe to delete only with every pull request settled and nothing unsaved", () => {
    expect(isSafe(worktree("a"))).toBe(true);
    const open = makePullRequest("r-c", 2);
    expect(isSafe(worktree("c", { pull_requests: [open] }))).toBe(false);
    expect(isSafe(worktree("d", { uncommitted: 1 }))).toBe(false);
    expect(isSafe(worktree("e", { unpushed: 2 }))).toBe(false);
  });

  it("are safe to delete without a pull request once the branch is pushed and nothing is unsaved", () => {
    const none = { pull_requests: [] };
    expect(isSafe(worktree("a", none))).toBe(true);
    // No branch of its own on the remote: the work may be meant to go somewhere still.
    expect(isSafe(worktree("b", { ...none, upstream: false }))).toBe(false);
    expect(isSafe(worktree("c", { ...none, uncommitted: 1 }))).toBe(false);
    expect(isSafe(worktree("d", { ...none, unpushed: 1 }))).toBe(false);
    // With a pull request, whether the branch is pushed is the pull request's business.
    expect(isSafe(worktree("e", { upstream: false }))).toBe(true);
  });

  it("are never safe to delete while a session may still write there", () => {
    for (const status of ["queued", "preparing", "running", "waiting"] as const) {
      expect(isSafe(worktree("a", { session_status: status }))).toBe(false);
      expect(isSafe(worktree("b", { session_status: status, pull_requests: [] }))).toBe(false);
    }
    for (const status of ["review", "shipping", "done", "failed", "cancelled"] as const)
      expect(isSafe(worktree("c", { session_status: status }))).toBe(true);
  });

  it("say what deleting one would lose", () => {
    expect(unsavedWords(worktree("a"))).toBeUndefined();
    expect(unsavedWords(worktree("a", { uncommitted: 1, unpushed: 3 }))).toBe(
      "1 uncommitted file, 3 unpushed commits",
    );
  });

  it("filter by repo and safety, and sort by activity, size or repo", () => {
    const all = [
      worktree("old", { last_activity: 1, size_bytes: 99 }),
      worktree("web", { repo_id: "web", repo_name: "web", last_activity: 5 }),
      worktree("dirty", { uncommitted: 2, last_activity: 9 }),
    ];
    const keys = (list: WorktreeInfo[]) => list.map((one) => one.session_id);
    expect(keys(viewWorktrees(all, { safeOnly: false, sort: "activity" }))).toEqual([
      "s-dirty",
      "s-web",
      "s-old",
    ]);
    expect(keys(viewWorktrees(all, { safeOnly: false, sort: "size" }))[0]).toBe("s-old");
    // A size not measured yet is said so, and sorts last.
    const unknown = worktree("big", { size_bytes: null });
    expect(keys(viewWorktrees([unknown, ...all], { safeOnly: false, sort: "size" })).at(-1)).toBe(
      "s-big",
    );
    expect([worktreeSize(unknown), worktreeSize(all[0])]).toEqual(["size unknown", "99 B"]);
    expect([sizesPending([unknown]), sizesPending(all)]).toEqual([true, false]);
    expect(keys(viewWorktrees(all, { safeOnly: false, sort: "repo" }))).toEqual([
      "s-dirty",
      "s-old",
      "s-web",
    ]);
    expect(keys(viewWorktrees(all, { safeOnly: true, sort: "activity" }))).toEqual([
      "s-web",
      "s-old",
    ]);
    expect(keys(viewWorktrees(all, { repo: "web", safeOnly: false, sort: "activity" }))).toEqual([
      "s-web",
    ]);
    expect(worktreeRepos(all)).toEqual([
      { id: "api", name: "api" },
      { id: "web", name: "web" },
    ]);
    expect(worktreeKey(all[0])).toBe("s-old/r-old");
  });
});
