import { describe, expect, it } from "vite-plus/test";
import {
  choiceOf,
  cronOf,
  inWords,
  switchedTo,
  toggledDays,
  weekdayAndTime,
  type Schedule,
} from "./schedule";

describe("the schedule choices and their cron expressions", () => {
  const EXPRESSIONS: readonly [Schedule, string][] = [
    [{ kind: "daily", hour: 2, minute: 0 }, "0 2 * * *"],
    [{ kind: "weekdays", hour: 8, minute: 30 }, "30 8 * * 1-5"],
    [{ kind: "weekly", hour: 9, minute: 5, days: [1, 3, 5] }, "5 9 * * 1,3,5"],
    [{ kind: "weekly", hour: 9, minute: 5, days: [0, 6] }, "5 9 * * 0,6"],
    [{ kind: "hours", every: 6, minute: 15 }, "15 */6 * * *"],
    [{ kind: "custom", cron: "*/10 * 1 * *" }, "*/10 * 1 * *"],
  ];

  it.each(EXPRESSIONS)("%j is %s, and back", (schedule, cron) => {
    expect(cronOf(schedule)).toBe(cron);
    expect(choiceOf(cron)).toEqual(schedule);
  });

  it("writes the days in the week's order of the cron, whatever order they were picked in", () => {
    expect(cronOf({ kind: "weekly", hour: 1, minute: 2, days: [5, 1, 3] })).toBe("2 1 * * 1,3,5");
  });

  it("opens an expression on the choice that matches it, and anything else on Custom", () => {
    expect(choiceOf("0 2 * * *")).toEqual({ kind: "daily", hour: 2, minute: 0 });
    expect(choiceOf("0 8 * * 1-5")).toEqual({ kind: "weekdays", hour: 8, minute: 0 });
    expect(choiceOf("0 8 * * 1-3")).toEqual({
      kind: "weekly",
      hour: 8,
      minute: 0,
      days: [1, 2, 3],
    });
    expect(choiceOf("0 8 * * 7")).toEqual({ kind: "weekly", hour: 8, minute: 0, days: [0] });
    expect(choiceOf("0 */4 * * *")).toEqual({ kind: "hours", every: 4, minute: 0 });
    for (const other of [
      "",
      "0 8 * *",
      "0 8 * * * *",
      "*/5 * * * *",
      "0 8 1 * *",
      "0 8 * 1-6 *",
      "0 24 * * *",
      "60 8 * * *",
      "00 8 * * *",
      "0 */24 * * *",
      "0 */4 * * 1",
      "0 8 * * 3-1",
      "0 8 * * 8",
      "0 8 * * mon",
      "@daily",
    ]) {
      expect(choiceOf(other), other).toEqual({ kind: "custom", cron: other });
    }
  });

  it("tidies the spaces of a custom expression", () => {
    expect(cronOf({ kind: "custom", cron: "  0   8 * *  1 " })).toBe("0 8 * * 1");
  });

  it("keeps the time of day when the kind changes", () => {
    const weekdays: Schedule = { kind: "weekdays", hour: 8, minute: 30 };
    expect(switchedTo("daily", weekdays)).toEqual({ kind: "daily", hour: 8, minute: 30 });
    expect(switchedTo("weekly", weekdays)).toEqual({
      kind: "weekly",
      hour: 8,
      minute: 30,
      days: [1],
    });
    expect(switchedTo("hours", weekdays)).toEqual({ kind: "hours", every: 6, minute: 30 });
    expect(switchedTo("custom", weekdays)).toEqual({ kind: "custom", cron: "30 8 * * 1-5" });
    expect(switchedTo("daily", { kind: "custom", cron: "*/5 * * * *" })).toEqual({
      kind: "daily",
      hour: 2,
      minute: 0,
    });
    expect(switchedTo("weekdays", weekdays)).toBe(weekdays);
  });

  it("toggles a day, and keeps at least one", () => {
    expect(toggledDays([1], 3)).toEqual([1, 3]);
    expect(toggledDays([1, 3], 3)).toEqual([1]);
    expect(toggledDays([1], 1)).toEqual([1]);
  });
});

describe("the words of a next run", () => {
  const NOW = 1_800_000_000_000;
  const MINUTE = 60_000;
  const HOUR = 60 * MINUTE;
  it.each([
    [10_000, "in under a minute"],
    [15 * MINUTE, "in 15 min"],
    [15 * HOUR + 20 * MINUTE, "in 15 h"],
    [2 * 24 * HOUR + 5 * HOUR, "in 2 d"],
    [-5, "in under a minute"],
  ])("%i ms ahead is %s", (ahead, words) => {
    expect(inWords(NOW + ahead, NOW)).toBe(words);
  });

  it("names the weekday and the time", () => {
    expect(weekdayAndTime(new Date(2026, 11, 14, 8, 5).getTime())).toBe("Mon 08:05");
    expect(weekdayAndTime(new Date(2026, 11, 15, 0, 0).getTime())).toBe("Tue 00:00");
  });
});
