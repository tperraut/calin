import type { WorktreeInfo } from "@calin/client/gen/WorktreeInfo";
import { makePullRequest } from "@calin/client/testing/fixtures";
import { describe, expect, it } from "vite-plus/test";
import { runnerLabel } from "../../model/choices";
import {
  moved,
  pairLabel,
  resetsIn,
  retentionOf,
  sizeOf,
  untilOf,
  windowLabel,
  withEntry,
  worktreeState,
} from "./model";

const worktree = (patch: Partial<WorktreeInfo> = {}): WorktreeInfo => ({
  session_id: "s1",
  session_title: "Export",
  session_status: "done",
  last_activity: 0,
  session_repo_id: "r1",
  repo_id: "api",
  repo_name: "api",
  branch: "tp-export",
  path: "/code/api/.worktrees/export",
  size_bytes: null,
  uncommitted: 0,
  unpushed: 0,
  upstream: false,
  pull_requests: [],
  ...patch,
});

describe("names", () => {
  it("names a runner and a pair as the user knows them", () => {
    expect(runnerLabel("claude")).toBe("Claude Code");
    expect(runnerLabel("mock")).toBe("mock");
    expect(pairLabel({ runner: "codex", model: "gpt-6" })).toBe("Codex · gpt-6");
    expect(pairLabel({ runner: "codex", model: null })).toBe("Codex");
  });
});

describe("withEntry and moved", () => {
  it("sets and removes one key without changing the record it was given", () => {
    const record = { claude: "opus" };
    expect(withEntry(record, "codex", "gpt-6")).toEqual({ claude: "opus", codex: "gpt-6" });
    expect(withEntry(record, "claude", undefined)).toEqual({});
    expect(record).toEqual({ claude: "opus" });
  });

  it("moves an item by one place and stops at the ends", () => {
    expect(moved(["a", "b", "c"], 1, -1)).toEqual(["b", "a", "c"]);
    expect(moved(["a", "b", "c"], 1, 1)).toEqual(["a", "c", "b"]);
    expect(moved(["a", "b"], 0, -1)).toEqual(["a", "b"]);
    expect(moved(["a", "b"], 1, 1)).toEqual(["a", "b"]);
  });
});

describe("retentionOf", () => {
  it("reads an absent retention as no limit at all", () => {
    expect(retentionOf(undefined)).toEqual({ keep_finished: 0, idle_days: 0, archived_days: 0 });
    expect(retentionOf(null).idle_days).toBe(0);
    expect(retentionOf({ keep_finished: 10, idle_days: 14, archived_days: 30 }).keep_finished).toBe(
      10,
    );
  });
});

describe("worktreeState", () => {
  it("is in use while the task runs or waits", () => {
    expect(worktreeState(worktree({ session_status: "queued" }))).toBe("in-use");
    expect(worktreeState(worktree({ session_status: "preparing" }))).toBe("in-use");
    expect(worktreeState(worktree({ session_status: "running" }))).toBe("in-use");
    expect(worktreeState(worktree({ session_status: "waiting", unpushed: 2 }))).toBe("in-use");
  });

  it("reports idle sessions independently of uncommitted files, unpushed commits and open pull requests", () => {
    expect(worktreeState(worktree({ session_status: "review", uncommitted: 1 }))).toBe("idle");
    expect(worktreeState(worktree({ session_status: "shipping", unpushed: 1 }))).toBe("idle");
    expect(worktreeState(worktree({ session_status: "failed" }))).toBe("idle");
    expect(worktreeState(worktree({ session_status: "cancelled" }))).toBe("idle");
    expect(
      worktreeState(worktree({ pull_requests: [makePullRequest("r1", 1, { state: "open" })] })),
    ).toBe("idle");
  });

  it("does not promise deletion even after a merge or a push", () => {
    const merged = [makePullRequest("r1", 1, { state: "merged" })];
    expect(worktreeState(worktree({ pull_requests: merged }))).toBe("idle");
    expect(worktreeState(worktree({ upstream: true }))).toBe("idle");
    expect(worktreeState(worktree({ upstream: false }))).toBe("idle");
  });
});

describe("sizeOf", () => {
  it("says when the size is not measured yet, and shortens the rest", () => {
    expect(sizeOf(null)).toBe("size unknown");
    expect(sizeOf(512)).toBe("512 B");
    expect(sizeOf(48_200_000)).toBe("48.2 MB");
  });
});

describe("plan windows", () => {
  it("names the two known windows and keeps the server's name for another", () => {
    expect(windowLabel("five_hour")).toBe("5-hour window");
    expect(windowLabel("seven_day")).toBe("7-day window");
    expect(windowLabel("weekly_opus")).toBe("weekly opus");
  });

  it("says when a window resets, and nothing when the server gives no time", () => {
    const now = 1_000_000_000;
    expect(resetsIn(null, now)).toBeUndefined();
    expect(resetsIn(now + 5 * 60_000, now)).toBe("resets in 5 min");
    expect(resetsIn(now + 2 * 3_600_000, now)).toBe("resets in 2 h");
    expect(resetsIn(now + 4 * 86_400_000, now)).toBe("resets in 4 d");
  });

  it("says how long until a time, and no less than nothing once it passed", () => {
    const now = 1_000_000_000;
    expect(untilOf(now + 10 * 60_000, now)).toBe("in 10 min");
    expect(untilOf(now - 60_000, now)).toBe("in 0 min");
  });
});
