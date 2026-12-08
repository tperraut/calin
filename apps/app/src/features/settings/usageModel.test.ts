import type { UsageSeries } from "@calin/client/gen/UsageSeries";
import { describe, expect, it } from "vite-plus/test";
import { DEFAULT_USAGE_VIEW } from "../../app/address";
import { change, dateLabel, niceStep, periodRange, stack, usageQuery } from "./usageModel";

const group = (key: string, cost_usd: number, tokens_in = 0, tokens_out = 0) => ({
  key,
  cost_usd,
  tokens_in,
  tokens_out,
});

/** Three days of two groups, the last day empty. */
const series: UsageSeries = {
  bucket: "day",
  keys: [
    { key: "a", label: "A", other: false },
    { key: "b", label: "B", other: false },
  ],
  points: [
    { date: "2026-11-10", groups: [group("a", 1, 1000, 500), group("b", 0.5, 200, 100)] },
    { date: "2026-11-11", groups: [group("a", 2, 4000, 1000)] },
    { date: "2026-11-12", groups: [] },
  ],
};

describe("the chart's scale and stacking", () => {
  it("stacks the groups from the bottom up on a scale that ends at a round number", () => {
    const shown = stack(series, "cost", 200);
    expect(shown.max).toBe(2);
    expect(shown.ticks.map((tick) => tick.value)).toEqual([0, 0.5, 1, 1.5, 2]);
    expect(shown.ticks.map((tick) => tick.y)).toEqual([200, 150, 100, 50, 0]);
    expect(shown.ticks.map((tick) => tick.label)).toEqual([
      "$0.00",
      "$0.50",
      "$1.00",
      "$1.50",
      "$2.00",
    ]);
    // 100 px per dollar: a is 100 high from the baseline, b sits on top of it.
    expect(shown.bars[0]?.segments).toEqual([
      { key: "a", value: 1, y: 100, height: 100 },
      { key: "b", value: 0.5, y: 50, height: 50 },
    ]);
    expect(shown.bars[1]?.segments).toEqual([{ key: "a", value: 2, y: 0, height: 200 }]);
    expect(shown.bars[2]?.segments).toEqual([]);
    expect(shown.bars.map((bar) => bar.total)).toEqual([1.5, 2, 0]);
  });

  it("counts tokens in and out together when the measure is tokens", () => {
    const shown = stack(series, "tokens", 100);
    expect(shown.bars.map((bar) => bar.total)).toEqual([1800, 5000, 0]);
    // 5000 needs steps of 2000 to stay within four; the scale ends at 6000.
    expect(shown.max).toBe(6000);
    expect(shown.ticks.map((tick) => tick.label)).toEqual(["0", "2k", "4k", "6k"]);
    expect(shown.bars[1]?.segments[0]?.height).toBeCloseTo(83.33, 1);
  });

  it("has a scale of one when nothing was used", () => {
    const shown = stack({ ...series, points: [{ date: "2026-11-10", groups: [] }] }, "cost", 100);
    expect(shown.max).toBe(1);
    expect(shown.bars[0]?.segments).toEqual([]);
  });

  it.each([
    [0, 1],
    [0.3, 0.1],
    [1.5, 0.5],
    [2, 0.5],
    [4, 1],
    [9, 2.5],
    [12, 5],
    [1000, 250],
  ])("steps a scale that reaches %s by %s, in at most four steps", (max, step) => {
    expect(niceStep(max)).toBeCloseTo(step);
    expect(Math.ceil(max / niceStep(max))).toBeLessThanOrEqual(4);
  });
});

describe("the figures", () => {
  it("compares with the period before, and says nothing when there is none", () => {
    expect(change(15, 10)).toEqual({ percent: 50, up: true });
    expect(change(5, 10)).toEqual({ percent: 50, up: false });
    expect(change(10, 10)).toEqual({ percent: 0, up: true });
    expect(change(5, 0)).toBeUndefined();
    expect(change(5, undefined)).toBeUndefined();
  });

  it("labels days, weeks and months", () => {
    expect(dateLabel("2026-11-09", "day")).toBe("Nov 9");
    expect(dateLabel("2026-11-09", "week", true)).toBe("Nov 9, 2026");
    expect(dateLabel("2026-11-01", "month")).toBe("Nov 2026");
  });
});

describe("the request of a view", () => {
  const now = new Date(2026, 10, 12, 15, 30);
  const midnight = (day: number) => new Date(2026, 10, day).getTime();

  it("covers whole local days up to the end of today", () => {
    expect(periodRange("today", now)).toEqual({ from: midnight(12), to: midnight(13) });
    expect(periodRange("7", now)).toEqual({ from: midnight(6), to: midnight(13) });
    expect(periodRange("30", now).from).toBe(new Date(2026, 9, 14).getTime());
    expect(periodRange("all", now)).toEqual({ from: 0 });
  });

  it("carries the grouping and every filter", () => {
    const view = { ...DEFAULT_USAGE_VIEW, by: "role" as const, repo: ["api"], model: ["~"] };
    expect(usageQuery(view, now)).toEqual({
      from: midnight(6),
      to: midnight(13),
      by: "role",
      repo: ["api"],
      runner: [],
      model: ["~"],
      role: [],
    });
  });
});
