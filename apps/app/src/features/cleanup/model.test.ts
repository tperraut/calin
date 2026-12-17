import { makeCleanupItem } from "@calin/client/testing/fixtures";
import { describe, expect, it } from "vite-plus/test";
import {
  countWords,
  deletesWords,
  isUnsaved,
  offersCleanup,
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
    expect(countWords(items)).toBe("2 worktrees and 2 branches");
    expect(countWords([makeCleanupItem({ merged: undefined })])).toBe("1 worktree");
    expect(countWords([])).toBe("nothing");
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
    const request = requestFor({ scope: "unused" }, [makeCleanupItem({ uncommitted: 2 })]);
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
    });
  });

  it("offers the archive dialog only when everything is merged", () => {
    const items = [makeCleanupItem()];
    expect(offersCleanup({ items, skipped: [], all_merged: true })).toBe(true);
    expect(offersCleanup({ items, skipped: [], all_merged: false })).toBe(false);
    expect(offersCleanup({ items: [], skipped: [], all_merged: true })).toBe(false);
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
