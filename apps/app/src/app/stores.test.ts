import { TOPIC_SESSIONS } from "@calin/client/api/socket";
import type { Session } from "@calin/client/gen/Session";
import { deferred, fakeApi, FakeSocket, makeSession } from "@calin/client/testing/fixtures";
import { flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { settle } from "../test/render";
import { createSessions, upsertSession } from "./sessions";
import { phoneHeading } from "./titles";
import {
  createUsage,
  formatCost,
  formatPercent,
  formatReset,
  providers,
  REFRESH_NOTE_MS,
  startOfDay,
} from "./usage";

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

describe("the sessions store", () => {
  it("keeps a merge received while the initial task list was loading", async () => {
    const socket = new FakeSocket();
    const list = deferred<Session[]>();
    const sessions = createSessions(fakeApi({ listSessions: () => list.promise }), socket);
    const task = (state: "merged" | "open", head_seq: number) =>
      makeSession("a", 1000, {
        head_seq,
        pull_requests: [{ repo_id: "web", number: 7, state, checks: "none", review: "none" }],
      });
    sessions.start();
    socket.emit(TOPIC_SESSIONS, { op: "session_upserted", session: task("merged", 2) });
    socket.emit(TOPIC_SESSIONS, { op: "session_upserted", session: makeSession("b") });
    list.resolve([task("open", 1), makeSession("c")]);
    await settle();
    expect(sessions.get("a")?.pull_requests[0].state).toBe("merged");
    expect(sessions.list().map((session) => session.id)).toEqual(["a", "c", "b"]);
  });

  it("replaces a session by id, or adds it", () => {
    const a = makeSession("a");
    const b = makeSession("b");
    expect(upsertSession([a], { ...a, title: "renamed" }).map((s) => s.title)).toEqual(["renamed"]);
    expect(upsertSession([a], b).map((s) => s.id)).toEqual(["a", "b"]);
  });

  it("loads, follows the socket and stops following", async () => {
    const socket = new FakeSocket();
    const sessions = createSessions(
      fakeApi({ listSessions: () => Promise.resolve([makeSession("a")]) }),
      socket,
    );
    const stop = sessions.start();
    await settle();
    expect(sessions.loaded()).toBe(true);
    expect(sessions.list().map((s) => s.id)).toEqual(["a"]);
    socket.emit(TOPIC_SESSIONS, { op: "session_upserted", session: makeSession("b") });
    flush();
    expect(sessions.get("b")?.id).toBe("b");
    stop();
    expect(socket.subscriberCount(TOPIC_SESSIONS)).toBe(0);
  });

  it("tells who asked which repo's pull requests changed, until they stop", () => {
    const socket = new FakeSocket();
    const sessions = createSessions(fakeApi({ listSessions: () => Promise.resolve([]) }), socket);
    sessions.start();
    const heard: string[] = [];
    const stop = sessions.onWorkChanged((repoId) => heard.push(repoId));
    socket.emit(TOPIC_SESSIONS, { op: "work_changed", repo_id: "api" });
    stop();
    socket.emit(TOPIC_SESSIONS, { op: "work_changed", repo_id: "web" });
    expect(heard).toEqual(["api"]);
  });

  it("shows the automatic resume setting at once, and keeps it when the route refuses", async () => {
    const setAutoResume = vi.fn(() => Promise.resolve());
    const api = fakeApi({ listSessions: () => Promise.resolve([makeSession("a")]), setAutoResume });
    const sessions = createSessions(api, new FakeSocket());
    sessions.start();
    await settle();
    expect(sessions.get("a")?.auto_resume).toBeUndefined();
    await sessions.setAutoResume("a", false);
    expect(setAutoResume).toHaveBeenCalledWith("a", false);
    expect(sessions.get("a")?.auto_resume).toBe(false);
    const refused = fakeApi({
      listSessions: () => Promise.resolve([makeSession("b")]),
      setAutoResume: () => Promise.reject(new Error("refused")),
    });
    const other = createSessions(refused, new FakeSocket());
    other.start();
    await settle();
    await expect(other.setAutoResume("b", false)).rejects.toThrow("refused");
    expect(other.get("b")?.auto_resume).toBeUndefined();
  });

  it("shows the advisor setting at once, and keeps it when the route refuses", async () => {
    const setAdvisor = vi.fn(() => Promise.resolve());
    const api = fakeApi({ listSessions: () => Promise.resolve([makeSession("a")]), setAdvisor });
    const sessions = createSessions(api, new FakeSocket());
    sessions.start();
    await settle();
    expect(sessions.get("a")?.advisor).toBeUndefined();
    await sessions.setAdvisor("a", true);
    expect(setAdvisor).toHaveBeenCalledWith("a", true);
    expect(sessions.get("a")?.advisor).toBe(true);
    const refused = fakeApi({
      listSessions: () => Promise.resolve([makeSession("b")]),
      setAdvisor: () => Promise.reject(new Error("refused")),
    });
    const other = createSessions(refused, new FakeSocket());
    other.start();
    await settle();
    await expect(other.setAdvisor("b", true)).rejects.toThrow("refused");
    expect(other.get("b")?.advisor).toBeUndefined();
  });

  it("keeps the list when archiving fails", async () => {
    const api = fakeApi({
      listSessions: () => Promise.resolve([makeSession("a")]),
      setArchived: () => Promise.reject(new Error("refused")),
    });
    const sessions = createSessions(api, new FakeSocket());
    sessions.start();
    await settle();
    await expect(sessions.setArchived("a", true)).rejects.toThrow("refused");
    expect(sessions.get("a")?.archived).not.toBe(true);
  });
});

describe("usage", () => {
  it("makes one provider per runner: Claude, Codex, then the others by id, a missing window absent", () => {
    const five = { name: "five_hour", used: 0.2, resets_at: 111, refused: false };
    const seven = { name: "seven_day", used: 0.12, resets_at: null, refused: false };
    const limits = [
      { runner: "zed", reported_at: 1, windows: [five] },
      { runner: "mock", reported_at: 1, windows: [seven] },
      { runner: "codex", reported_at: 1, windows: [five, seven] },
      { runner: "claude", reported_at: 1, windows: [{ ...five, used: 0.38, refused: true }] },
      // A window of another name only: nothing the status bar draws.
      { runner: "other", reported_at: 1, windows: [{ ...five, name: "opus" }] },
      { runner: "none", reported_at: 1, windows: [] },
    ];
    const found = providers(limits);
    expect(found.map((provider) => provider.runner)).toEqual(["claude", "codex", "mock", "zed"]);
    expect(found[0]).toEqual({
      runner: "claude",
      fiveHour: { used: 0.38, resets_at: 111, refused: true },
      sevenDay: undefined,
    });
    expect(found[2].fiveHour).toBeUndefined();
    expect(found[2].sevenDay).toEqual({ used: 0.12, resets_at: null, refused: false });
    expect(providers([])).toEqual([]);
  });

  it("writes the time compactly: hours and minutes without the unit, days, minutes", () => {
    const now = 1_000_000_000_000;
    const after = (ms: number) => formatReset(now + ms, now, true);
    expect(after(2 * HOUR + 43 * MINUTE + 5_000)).toBe("2 h 43");
    expect(after(2 * HOUR + 3 * MINUTE)).toBe("2 h 03");
    expect(after(HOUR)).toBe("1 h 00");
    expect(after(2 * DAY + 5 * HOUR + 59 * MINUTE)).toBe("2 d 5 h");
    expect(after(12 * MINUTE)).toBe("12 min");
    expect(formatReset(null, now, true)).toBeUndefined();
  });

  it("keeps the numbers and shows a note for a few seconds when a forced refresh fails", async () => {
    vi.useFakeTimers();
    try {
      const getUsageLimits = vi
        .fn()
        .mockResolvedValueOnce([
          {
            runner: "claude",
            reported_at: 1,
            windows: [{ name: "five_hour", used: 0.3, resets_at: null, refused: false }],
          },
        ])
        .mockRejectedValueOnce(new Error("the CLI is signed out"));
      const usage = createUsage(fakeApi({ getUsageLimits, getUsage: () => Promise.reject(1) }));
      usage.refresh();
      await vi.advanceTimersByTimeAsync(0);
      expect(usage.providers()).toHaveLength(1);
      const pending = usage.refreshNow();
      flush();
      expect(usage.refreshing()).toBe(true);
      await pending;
      expect(getUsageLimits).toHaveBeenLastCalledWith({ fresh: true });
      expect(usage.refreshing()).toBe(false);
      expect(usage.refreshNote()).toBe("the CLI is signed out");
      expect(usage.providers()[0].fiveHour?.used).toBe(0.3);
      await vi.advanceTimersByTimeAsync(REFRESH_NOTE_MS);
      expect(usage.refreshNote()).toBeUndefined();
    } finally {
      vi.useRealTimers();
    }
  });

  it("writes the time before a reset with days and hours, hours and minutes, or minutes", () => {
    const now = 1_000_000_000_000;
    const after = (ms: number) => formatReset(now + ms, now);
    expect(after(2 * DAY + 5 * HOUR + 59 * MINUTE)).toBe("2 d 5 h");
    expect(after(DAY)).toBe("1 d 0 h");
    expect(after(3 * HOUR + 10 * MINUTE)).toBe("3 h 10 min");
    expect(after(59 * MINUTE + 59_000)).toBe("59 min");
    expect(after(10_000)).toBe("1 min");
  });

  it("writes nothing for a reset that is unknown or past", () => {
    expect(formatReset(null, 5)).toBeUndefined();
    expect(formatReset(undefined, 5)).toBeUndefined();
    expect(formatReset(5, 5)).toBeUndefined();
    expect(formatReset(4, 5)).toBeUndefined();
  });

  it("asks for the cost since the browser's midnight", () => {
    const getUsage = vi.fn(() => Promise.reject(new Error("offline")));
    const usage = createUsage(fakeApi({ getUsage }), () => new Date(2026, 11, 4, 15, 30));
    usage.refresh();
    expect(getUsage).toHaveBeenCalledWith({ from: new Date(2026, 11, 4).getTime() });
    expect(startOfDay(new Date(2026, 0, 1, 0, 0, 1))).toBe(new Date(2026, 0, 1).getTime());
  });

  it("writes the numbers as the status bar shows them", () => {
    expect(formatCost(4.123)).toBe("$4.12");
    expect(formatPercent(0.384)).toBe("38%");
  });
});

describe("the phone's top bar", () => {
  it("has no Back on the five bottom-bar places", () => {
    for (const address of [
      { view: "inbox" },
      { view: "github", list: "pulls" },
      { view: "new" },
      { view: "search" },
      { view: "settings" },
    ] as const) {
      expect(phoneHeading(address).back).toBeUndefined();
    }
  });

  it("goes back to where a page belongs", () => {
    expect(
      phoneHeading({ view: "task", task: "s1", tool: "flow", panel: "info" }, "Export"),
    ).toEqual({
      title: "Export",
      back: "/",
    });
    expect(phoneHeading({ view: "settings", page: "doctor" })).toEqual({
      title: "Doctor",
      back: "/settings",
    });
    expect(phoneHeading({ view: "github", list: "issues", preview: "acme/api/1" })).toEqual({
      title: "Issue",
      back: "/github/issues",
    });
    expect(phoneHeading({ view: "github", list: "pulls", preview: "acme/api/1" })).toEqual({
      title: "Pull request",
      back: "/github/pulls",
    });
  });
});
