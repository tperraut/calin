import { describe, expect, test } from "vite-plus/test";
import {
  agentUsage,
  byCost,
  costWords,
  fullest,
  limitsOf,
  planUse,
  sessionTreeUsage,
  shortWindow,
  treeUsage,
  usageWords,
} from "./sessionUse";

const window = (name: string, used: number, refused = false) => ({
  name,
  used,
  resets_at: null,
  refused,
});

describe("a session's use", () => {
  test("a tree's use adds its children's", () => {
    expect(treeUsage({ tokens: 10, cost_usd: 1 }, [{ tokens: 5, cost_usd: 0.5 }, null])).toEqual({
      tokens: 15,
      cost_usd: 1.5,
    });
  });

  test("a session's tree use is its live totals and the others' as listed", () => {
    const own = { cost_usd: 1, tokens_in: 10, tokens_out: 5 };
    const tree = [
      { id: "root", usage: { tokens: 99, cost_usd: 9 } },
      { id: "child", usage: { tokens: 100, cost_usd: 2 } },
    ];
    expect(sessionTreeUsage(own, "root", tree)).toEqual({ tokens: 115, cost_usd: 3 });
    expect(sessionTreeUsage(null, "x", [])).toEqual({ tokens: 0, cost_usd: 0 });
  });

  test("reads short, the cost as an estimate, tokens when no cost was reported", () => {
    expect(usageWords({ tokens: 1_234_567, cost_usd: 0.4 })).toBe("1.2M tok · $0.4000");
    expect(costWords({ tokens: 3100, cost_usd: 2.5 })).toBe("≈ $2.50");
    // Codex on a ChatGPT plan reports tokens and no cost: never "$0.00".
    expect(costWords({ tokens: 3100, cost_usd: 0 })).toBe("3.1k tok");
    expect(costWords({ tokens: 0, cost_usd: 0 })).toBeUndefined();
  });

  test("shows the fuller 5-hour and weekly window of its runners, and leaves out the unknown", () => {
    const limits = [
      {
        runner: "claude",
        windows: [window("five_hour", 0.4), window("seven_day", 0.1), window("opus", 0.9)],
        reported_at: 1,
      },
      { runner: "codex", windows: [window("five_hour", 0.6, true)], reported_at: 1 },
    ];
    expect(planUse(limits)).toEqual([window("five_hour", 0.6, true), window("seven_day", 0.1)]);
    // The mock of dry run reports the 5-hour window only.
    expect(
      planUse([{ runner: "mock", windows: [window("five_hour", 0.2)], reported_at: 1 }]),
    ).toEqual([window("five_hour", 0.2)]);
    expect(planUse([])).toEqual([]);
  });

  test("items ordered by estimated cost, tokens breaking ties", () => {
    const used: Record<string, { cost_usd: number; tokens: number }> = {
      a: { cost_usd: 0.5, tokens: 10 },
      b: { cost_usd: 2, tokens: 5 },
      // Codex reports no cost: tokens order them.
      c: { cost_usd: 0, tokens: 900 },
      d: { cost_usd: 0, tokens: 30 },
    };
    expect(byCost(["d", "a", "c", "b"], (id) => used[id])).toEqual(["b", "a", "c", "d"]);
    expect(agentUsage({ cost_usd: 1, tokens_in: 3, tokens_out: 4 })).toEqual({
      cost_usd: 1,
      tokens: 7,
    });
  });

  test("limit windows of the runners in use", () => {
    const limits = [
      { runner: "claude", windows: [window("five_hour", 0.4)], reported_at: 1 },
      { runner: "codex", windows: [window("seven_day", 0.7)], reported_at: 1 },
    ];
    expect(limitsOf(limits, ["codex"]).map((r) => r.runner)).toEqual(["codex"]);
    expect(fullest(limits)?.name).toBe("seven_day");
    expect(fullest([])).toBeUndefined();
    expect(["five_hour", "seven_day", "60_hour_x", "plan"].map(shortWindow)).toEqual([
      "5h",
      "7d",
      "60h",
      "plan",
    ]);
  });
});
