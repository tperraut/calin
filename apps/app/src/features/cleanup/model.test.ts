import { makeCleanupContainer, makeCleanupItem } from "@calin/client/testing/fixtures";
import { describe, expect, it } from "vite-plus/test";
import {
  archiveNotice,
  archiveOffer,
  containerWords,
  countWords,
  deletesWords,
  isUnsaved,
  outcomeWords,
  requestFor,
  unsavedWords,
} from "./model";

describe("a clean-up in words", () => {
  it("says exactly what is deleted, where, and why", () => {
    const here = makeCleanupItem();
    expect(deletesWords(here)).toEqual([
      "Deletes the worktree folder on this machine.",
      "Deletes the branch calin/fix-abc123 on this machine (pull request #7 is merged).",
    ]);
    const both = makeCleanupItem({ worktree: false, remote_tip: "b".repeat(40) });
    expect(deletesWords(both)).toEqual([
      "Deletes the branch calin/fix-abc123 on this machine and on origin (pull request #7 is merged).",
    ]);
    const empty = makeCleanupItem({ merged: { kind: "empty" } });
    expect(deletesWords(empty)[1]).toContain("empty: nothing was committed on it");
    const kept = makeCleanupItem({ merged: undefined, branch_kept: "not merged" });
    expect(deletesWords(kept)[1]).toBe("Keeps the branch calin/fix-abc123: not merged.");
  });

  it("says what origin keeps, the ignored files that go, and the agent's own branch that stays", () => {
    const item = makeCleanupItem({
      remote_kept: "origin has commits this machine does not",
      ignored: 3,
      other_branch: { branch: "tp-login", merged: false, state: "not merged; on origin" },
    });
    expect(deletesWords(item)).toEqual([
      "Deletes the worktree folder on this machine, with 3 ignored files or folders (such as .env or build output).",
      "Deletes the branch calin/fix-abc123 on this machine (pull request #7 is merged). Origin keeps it: origin has commits this machine does not.",
      "Keeps the branch tp-login, which Calin did not create: not merged; on origin.",
    ]);
  });

  it("counts worktrees and branches", () => {
    const items = [
      makeCleanupItem(),
      makeCleanupItem({ worktree: false }),
      makeCleanupItem({ merged: undefined }),
    ];
    expect(countWords({ items, containers: [] })).toBe("2 worktrees and 2 branches");
    expect(countWords({ items: [makeCleanupItem({ merged: undefined })], containers: [] })).toBe(
      "1 worktree",
    );
    expect(countWords({ items: [], containers: [] })).toBe("nothing");
    const container = makeCleanupContainer();
    expect(countWords({ items: [], containers: [container] })).toBe("1 container");
    expect(countWords({ items: [makeCleanupItem()], containers: [container, container] })).toBe(
      "1 worktree, 1 branch and 2 containers",
    );
  });

  it("marks what would be lost", () => {
    expect(isUnsaved(makeCleanupItem())).toBe(false);
    const dirty = makeCleanupItem({ uncommitted: 2, unsaved_commits: 1 });
    expect(isUnsaved(dirty)).toBe(true);
    expect(unsavedWords(dirty)).toBe("2 uncommitted files and 1 unpushed commit");
    expect(unsavedWords(makeCleanupItem({ uncommitted: 1, unsaved_commits: 2 }))).toBe(
      "1 uncommitted file and 2 unpushed commits",
    );
  });

  it("asks for exactly the items shown, with their commits and the unsaved work shown", () => {
    const request = requestFor(
      { scope: "unused" },
      { items: [makeCleanupItem({ uncommitted: 2 })], containers: [makeCleanupContainer()] },
    );
    expect(request).toEqual({
      scope: { scope: "unused" },
      discard_unsaved: true,
      items: [
        {
          session_id: "s1",
          session_repo_id: "r1",
          branch: "calin/fix-abc123",
          worktree: true,
          local_tip: "a".repeat(40),
          uncommitted: 2,
          unsaved_commits: 0,
        },
      ],
      containers: [{ id: "c".repeat(64), engine: "podman", session_id: "s1" }],
    });
  });

  it("offers a task's worktrees only when everything is merged, and its containers always", () => {
    const items = [makeCleanupItem()];
    const skip = { ...makeCleanupItem(), reason: "git could not read it" };
    const containers = [makeCleanupContainer()];
    const merged = { items, skipped: [], all_merged: true };
    const unmerged = { items, skipped: [skip], all_merged: false };
    expect(archiveOffer(merged)).toEqual(merged);
    expect(archiveOffer({ ...merged, containers })).toEqual({ ...merged, containers });
    expect(archiveOffer(unmerged)).toBeUndefined();
    expect(archiveOffer({ ...unmerged, containers: [] })).toBeUndefined();
    expect(archiveOffer({ ...unmerged, containers })).toEqual({
      items: [],
      skipped: [],
      all_merged: false,
      containers,
    });
    expect(archiveOffer({ items: [], skipped: [], all_merged: true })).toBeUndefined();
  });

  it("says what a container is, and when its anonymous volumes may go too", () => {
    expect(containerWords(makeCleanupContainer())).toEqual([
      "podman, running (stopped first), id cccccccccccc",
    ]);
    const passing = makeCleanupContainer({ running: false, auto_remove: true });
    expect(containerWords(passing)).toEqual([
      "podman, stopped, id cccccccccccc",
      "Started with --rm: its anonymous volumes may be deleted with it.",
    ]);
  });

  it("says in the notice which containers went and why one stayed", () => {
    const cache = makeCleanupContainer({ id: "d".repeat(64), name: "cache" });
    const choice = { items: [], containers: [makeCleanupContainer(), cache] };
    const result = { items: [], containers: [{ id: "c".repeat(64) }, { id: cache.id }] };
    expect(archiveNotice("Shop", choice, result)).toEqual({
      tone: "done",
      text: "Archived “Shop”. Cleaned up 2 containers.",
      lines: [],
    });
    const refusing = {
      items: [],
      containers: [{ id: "c".repeat(64) }, { id: cache.id, refused: "podman: busy" }],
    };
    expect(archiveNotice("Shop", choice, refusing)).toEqual({
      tone: "error",
      text: "Archived “Shop”. Cleaned up 1 container.",
      lines: ["Container cache: not removed: podman: busy"],
    });
  });

  it("tells each outcome in one line", () => {
    const base = {
      session_id: "s1",
      session_repo_id: "r1",
      branch: "calin/x",
      worktree_removed: true,
      local_deleted: true,
      remote_deleted: false,
    };
    expect(outcomeWords(base)).toBe("worktree deleted, branch calin/x deleted here");
    expect(outcomeWords({ ...base, remote_deleted: true })).toContain("here and on origin");
    expect(
      outcomeWords({ ...base, worktree_removed: false, local_deleted: false, refused: "moved" }),
    ).toBe("nothing done. Refused: moved");
  });
});
