import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { click, find, findByText, mount, type, unmountAll } from "../test/render";
import { BudgetBar } from "./HoldBar";
import { UsageMeter } from "./UsageMeter";

afterEach(unmountAll);

const limits = [
  {
    runner: "claude",
    windows: [{ name: "five_hour", used: 0.42, resets_at: null, refused: false }],
    reported_at: 1,
  },
];

describe("UsageMeter", () => {
  it("says the share of the budget and the fullest window in one line", () => {
    const host = mount(() => (
      <UsageMeter
        used={{ tokens: 1_500, cost_usd: 0.2 }}
        budget={{ tokens: 2_000, cost_usd: null }}
        limits={limits}
        now={0}
      />
    ));
    expect(find(host, '[data-part="use"]').textContent).toBe("75% of budget");
    expect(find(host, '[data-part="window"]').textContent).toContain("5h 42%");
  });

  it("says the use without a budget, and nothing at all before anything is known", () => {
    const host = mount(() => (
      <>
        <UsageMeter used={{ tokens: 12_000, cost_usd: 0.5 }} budget={null} limits={[]} now={0} />
        <UsageMeter used={{ tokens: 0, cost_usd: 0 }} budget={null} limits={[]} now={0} />
      </>
    ));
    expect(host.querySelectorAll('[data-part="use"]')).toHaveLength(1);
    expect(find(host, '[data-part="use"]').textContent).toBe("12k tok · $0.5000");
  });

  it("edits the budget and lists who used it, most first", async () => {
    const onBudget = vi.fn(() => Promise.resolve());
    const host = mount(() => (
      <UsageMeter
        used={{ tokens: 1_500, cost_usd: 0.2 }}
        budget={{ tokens: 2_000, cost_usd: null }}
        limits={limits}
        now={0}
        onBudget={onBudget}
        parts={[
          { label: "lead · claude", tokens: 500 },
          { label: "Child: tests", tokens: 1_000 },
        ]}
      />
    ));
    await click(find(host, 'button[aria-label="Usage and limits"]'));
    const dialog = find(host, "dialog");
    const rows = [...dialog.querySelectorAll('[aria-label="Use by agent and child session"] li')];
    expect(rows.map((row) => row.textContent)).toEqual([
      "Child: tests1k tok67%",
      "lead · claude500 tok33%",
    ]);
    type(find<HTMLInputElement>(dialog, "input"), "5000");
    await click(findByText(dialog, "button", "Save"));
    expect(onBudget).toHaveBeenCalledWith({ tokens: 5000, cost_usd: null });
  });
});

describe("BudgetBar", () => {
  it("offers to raise, continue once or stop while the budget holds the next turn", async () => {
    const onContinue = vi.fn(() => Promise.resolve());
    const onStop = vi.fn(() => Promise.resolve());
    const host = mount(() => (
      <BudgetBar
        reason="budget"
        budget={{ tokens: 1_000, cost_usd: null }}
        used={{ tokens: 1_200, cost_usd: 0.1 }}
        onContinue={onContinue}
        onStop={onStop}
      />
    ));
    expect(host.textContent).toContain("Budget reached. 1.2k tok · $0.1000 used of 1k tokens.");
    expect(host.textContent).toContain("Raise it on the root session.");
    await click(findByText(host, "button", "Continue once"));
    await click(findByText(host, "button", "Stop"));
    expect(onContinue).toHaveBeenCalledOnce();
    expect(onStop).toHaveBeenCalledOnce();
  });
});
