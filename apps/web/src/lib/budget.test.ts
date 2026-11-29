import { describe, expect, test } from "vite-plus/test";
import {
  budgetFromFields,
  budgetUseWords,
  byUse,
  budgetShare,
  budgetWords,
  fullest,
  isNone,
  limitsOf,
  sessionTreeUsage,
  shareText,
  shareTone,
  shortWindow,
  treeUsage,
  usageWords,
} from "./budget";

const window = (name: string, used: number) => ({ name, used, resets_at: null, refused: false });

describe("budgets", () => {
  test("the larger share of either cap counts", () => {
    const both = { tokens: 1000, cost_usd: 2 };
    expect(budgetShare(both, { tokens: 800, cost_usd: 1 })).toBe(0.8);
    expect(budgetShare(both, { tokens: 100, cost_usd: 3 })).toBe(1.5);
    expect(budgetShare(null, { tokens: 9, cost_usd: 9 })).toBe(0);
    expect(budgetShare({ tokens: 0, cost_usd: null }, { tokens: 0, cost_usd: 0 })).toBe(1);
    expect(isNone({ tokens: null, cost_usd: null })).toBe(true);
  });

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

  test("budgets and use read short", () => {
    expect(budgetWords({ tokens: 2_000_000, cost_usd: 5 })).toBe("2M tokens or $5.00");
    expect(budgetWords({ tokens: null, cost_usd: null })).toBe("none");
    expect(usageWords({ tokens: 1_234_567, cost_usd: 0.4 })).toBe("1.2M tok · $0.4000");
    expect(shareText(0.624)).toBe("62%");
    expect(budgetUseWords({ tokens: 1800, cost_usd: 5 }, { tokens: 3100, cost_usd: 0.025 })).toBe(
      "3.1k of 1.8k tokens, $0.0250 of $5.00",
    );
    expect(budgetUseWords(null, { tokens: 10, cost_usd: 0 })).toBe("10 tok · $0.00");
    expect([0.5, 0.8, 1].map(shareTone)).toEqual(["success", "attention", "danger"]);
  });

  test("the form's fields make a budget, or nothing when one is not a number", () => {
    expect(budgetFromFields("2,000,000", "")).toEqual({ tokens: 2_000_000, cost_usd: null });
    expect(budgetFromFields("", "$5")).toEqual({ tokens: null, cost_usd: 5 });
    expect(budgetFromFields("", "")).toEqual({ tokens: null, cost_usd: null });
    expect(budgetFromFields("lots", "")).toBeUndefined();
    expect(budgetFromFields("", "-1")).toBeUndefined();
  });

  test("items ordered by use, each with its share", () => {
    const shares = byUse(["a", "b", "c"], (id) => ({ a: 10, b: 30, c: 0 })[id] ?? 0);
    expect(shares).toEqual([
      { item: "b", share: 0.75 },
      { item: "a", share: 0.25 },
      { item: "c", share: 0 },
    ]);
    expect(byUse(["x"], () => 0)).toEqual([{ item: "x", share: 0 }]);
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
