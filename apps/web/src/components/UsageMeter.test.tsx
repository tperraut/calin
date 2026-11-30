import { afterEach, describe, expect, it } from "vite-plus/test";
import { click, find, mount, unmountAll } from "../test/render";
import { UsageMeter } from "./UsageMeter";

afterEach(unmountAll);

const window = (name: string, used: number) => ({ name, used, resets_at: null, refused: false });
const limits = [
  {
    runner: "claude",
    windows: [window("five_hour", 0.42), window("seven_day", 0.07)],
    reported_at: 1,
  },
];

describe("UsageMeter", () => {
  it("says the estimated cost, then the 5-hour and the weekly use, in one line", () => {
    const host = mount(() => (
      <UsageMeter used={{ tokens: 1_500, cost_usd: 2.5 }} limits={limits} now={0} />
    ));
    const cost = find(host, '[data-part="cost"]');
    expect(cost.textContent).toBe("≈ $2.50");
    expect(cost.getAttribute("title")).toContain("Estimated cost");
    const windows = [...host.querySelectorAll('[data-part="window"]')].map(
      (one) => one.textContent,
    );
    expect(windows).toEqual(["· 5h 42%", "· 7d 7%"]);
    expect(host.textContent).not.toMatch(/budget/i);
  });

  it("says tokens when no cost was reported, leaves out unknown windows, and nothing before anything is known", () => {
    const host = mount(() => (
      <>
        <UsageMeter
          used={{ tokens: 12_000, cost_usd: 0 }}
          limits={[{ runner: "mock", windows: [window("five_hour", 0.2)], reported_at: 1 }]}
          now={0}
        />
        <UsageMeter used={{ tokens: 0, cost_usd: 0 }} limits={[]} now={0} />
      </>
    ));
    expect(host.querySelectorAll('[data-part="cost"]')).toHaveLength(1);
    expect(find(host, '[data-part="cost"]').textContent).toBe("12k tok");
    expect(host.querySelectorAll('[data-part="window"]')).toHaveLength(1);
  });

  it("lists who used it, highest cost first, and every window in its details", async () => {
    const host = mount(() => (
      <UsageMeter
        used={{ tokens: 1_500, cost_usd: 0.2 }}
        limits={limits}
        now={0}
        parts={[
          { label: "lead · claude", used: { tokens: 500, cost_usd: 0.05 } },
          { label: "Child: tests", used: { tokens: 1_000, cost_usd: 0.15 } },
        ]}
      />
    ));
    await click(find(host, 'button[aria-label="Cost and plan use"]'));
    const dialog = find(host, "dialog");
    const rows = [...dialog.querySelectorAll('[aria-label="Cost by agent and child session"] li')];
    expect(rows.map((row) => row.textContent)).toEqual([
      "Child: tests1k tok≈ $0.1500",
      "lead · claude500 tok≈ $0.0500",
    ]);
    expect(dialog.querySelectorAll('[data-part="meter"]')).toHaveLength(2);
  });
});
