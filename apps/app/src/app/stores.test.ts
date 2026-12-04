import { TOPIC_SESSIONS } from "@calin/client/api/socket";
import { fakeApi, FakeSocket, makeSession } from "@calin/client/testing/fixtures";
import { flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { settle } from "../test/render";
import { createSessions, upsertSession } from "./sessions";
import { phoneHeading } from "./titles";
import { createUsage, formatCost, formatPercent, quotas, startOfDay } from "./usage";

describe("the sessions store", () => {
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
  it("takes the fullest use of each plan window over every runner", () => {
    expect(
      quotas([
        {
          runner: "mock",
          reported_at: 1,
          windows: [{ name: "five_hour", used: 0.2, resets_at: null, refused: false }],
        },
        {
          runner: "claude",
          reported_at: 1,
          windows: [
            { name: "five_hour", used: 0.38, resets_at: null, refused: false },
            { name: "seven_day", used: 0.12, resets_at: null, refused: false },
          ],
        },
      ]),
    ).toEqual({ fiveHour: 0.38, sevenDay: 0.12 });
    expect(quotas([])).toEqual({ fiveHour: undefined, sevenDay: undefined });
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
