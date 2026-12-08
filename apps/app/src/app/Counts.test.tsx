import type { LimitWindow } from "@calin/client/gen/LimitWindow";
import type { RunnerLimits } from "@calin/client/gen/RunnerLimits";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../test/app";
import { find, unmountAll } from "../test/render";
import { describeProvider } from "./Counts";
import { formatResetAt } from "./usage";

const HOUR = 3_600_000;
const DAY = 24 * HOUR;

const window = (name: string, used: number, resetsIn: number | null, refused = false) =>
  ({
    name,
    used,
    resets_at: resetsIn === null ? null : Date.now() + resetsIn,
    refused,
  }) satisfies LimitWindow;

const report = (runner: string, windows: LimitWindow[]): RunnerLimits => ({
  runner,
  reported_at: 1,
  windows,
});

const two = [
  report("codex", [window("five_hour", 0, HOUR), window("seven_day", 0, DAY)]),
  report("claude", [
    window("five_hour", 0.18, 2 * HOUR + 43 * 60_000 + 30_000),
    window("seven_day", 0.53, 2 * DAY + 5 * HOUR + 30 * 60_000),
  ]),
];

const groups = (host: HTMLElement) => [...host.querySelectorAll<HTMLElement>("[data-provider]")];
const ringStroke = (ring: Element) =>
  [...ring.querySelectorAll("circle")][1].getAttribute("stroke") ?? "";

describe("the usage area of the status bar", () => {
  it("draws one group per runner, Claude then Codex then the others, each with its own mark", async () => {
    const { host } = await mountApp("/", {
      api: {
        getUsageLimits: () =>
          Promise.resolve([...two, report("mock", [window("five_hour", 0.4, HOUR)])]),
      },
    });
    const footer = find(host, "footer");
    expect(groups(footer).map((group) => group.dataset.provider)).toEqual([
      "claude",
      "codex",
      "mock",
    ]);
    const [claude, codex, mock] = groups(footer);
    expect(find(claude, "[data-icon]").dataset.icon).toBe("claude");
    expect(find(codex, "[data-icon]").dataset.icon).toBe("openai");
    // No brand mark: the initial in a small circle.
    expect(find(mock, "[data-icon]").dataset.icon).toBe("runner-letter");
    expect(find(mock, "[data-icon] text").textContent).toBe("M");
    expect(find(claude, '[aria-label="5 hour limit: 18% used"]').textContent).toBe("18");
    expect(claude.textContent).toContain("2 h 43");
    expect(claude.textContent).toContain("2 d 5 h");
  });

  it("leaves out a window the runner does not have, with the divider and the empty ring", async () => {
    const { host } = await mountApp("/", {
      api: {
        getUsageLimits: () =>
          Promise.resolve([
            report("claude", [window("seven_day", 0.5, DAY)]),
            report("codex", [window("five_hour", 0.1, 30 * 60_000), window("seven_day", 0.2, DAY)]),
          ]),
      },
    });
    const [claude, codex] = groups(find(host, "footer"));
    expect(claude.querySelectorAll("svg[aria-label$='used']")).toHaveLength(1);
    expect(claude.querySelector('[aria-label^="5 hour"]')).toBeNull();
    expect(claude.querySelector(".w-px")).toBeNull();
    expect(codex.querySelectorAll("svg[aria-label$='used']")).toHaveLength(2);
    expect(codex.querySelector(".w-px")).not.toBeNull();
    expect(codex.textContent).toContain("30 min");
  });

  it("says each group in full words, as its accessible name", async () => {
    const limits = two[1];
    const { host } = await mountApp("/", { api: { getUsageLimits: () => Promise.resolve(two) } });
    const claude = find(host, '[data-provider="claude"]');
    const [five, seven] = limits.windows;
    expect(claude.getAttribute("role")).toBe("img");
    expect(claude.getAttribute("aria-label")).toBe(
      `Claude Code: 5-hour window 18% used, resets ${formatResetAt(five.resets_at ?? 0)}; ` +
        `7-day window 53% used, resets ${formatResetAt(seven.resets_at ?? 0)}`,
    );
    expect(
      describeProvider({
        runner: "codex",
        fiveHour: { used: 1, resets_at: null, refused: true },
      }),
    ).toBe("Codex: 5-hour window 100% used (refused)");
  });

  it("colours a ring by its use: accent, question from 80 %, error when refused", async () => {
    const { host } = await mountApp("/", {
      api: {
        getUsageLimits: () =>
          Promise.resolve([
            report("claude", [window("five_hour", 0.79, HOUR), window("seven_day", 0.8, HOUR)]),
            report("codex", [window("five_hour", 0.3, HOUR, true)]),
          ]),
      },
    });
    const [claude, codex] = groups(find(host, "footer"));
    const [five, seven] = claude.querySelectorAll("svg[aria-label$='used']");
    expect(ringStroke(five)).toBe("var(--c-accent)");
    expect(ringStroke(seven)).toBe("var(--c-state-question)");
    expect(ringStroke(find(codex, "svg[aria-label$='used']"))).toBe("var(--c-state-error)");
  });

  it("puts the refresh button beside the link to the usage page, not in it", async () => {
    const { host } = await mountApp("/", { api: { getUsageLimits: () => Promise.resolve(two) } });
    const button = find(host, 'footer button[aria-label="Refresh the usage"]');
    expect(button.closest("a")).toBeNull();
    const link = find(host, "footer a[data-usage-link]");
    expect(link.getAttribute("href")).toBe("/settings/usage");
    expect(link.querySelector("button")).toBeNull();
    expect(link.querySelector('[data-provider="claude"]')).not.toBeNull();
    // The day's cost is its own link to the same page, on the right of the bar, after the use.
    const cost = find(host, "footer a[data-usage-cost]");
    expect(cost.getAttribute("href")).toBe("/settings/usage");
    expect(cost.textContent).toContain("today ≈ $4.12");
    expect(link.textContent).not.toContain("today");
    expect(link.compareDocumentPosition(cost) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it("asks for a fresh read on a click, spins and is busy meanwhile, then shows the new numbers", async () => {
    const answers: Array<(limits: RunnerLimits[]) => void> = [];
    const getUsageLimits = vi.fn((options?: { fresh?: boolean }) =>
      options?.fresh === true
        ? new Promise<RunnerLimits[]>((resolve) => answers.push(resolve))
        : Promise.resolve([report("claude", [window("five_hour", 0.18, HOUR)])]),
    );
    const getUsage = vi.fn(() =>
      Promise.resolve({
        from: 0,
        to: 0,
        by: "day" as const,
        totals: { cost_usd: 4.12, tokens_in: 0, tokens_out: 0, sessions: 1 },
        rows: [],
      }),
    );
    const { host } = await mountApp("/", { api: { getUsageLimits, getUsage } });
    const footer = find(host, "footer");
    const button = find(footer, 'button[aria-label="Refresh the usage"]');
    expect(find(footer, '[aria-label="5 hour limit: 18% used"]').textContent).toBe("18");
    const reads = getUsage.mock.calls.length;
    expect(button.getAttribute("aria-busy")).toBeNull();

    button.click();
    await until(() => button.getAttribute("aria-busy") === "true");
    expect(getUsageLimits).toHaveBeenLastCalledWith({ fresh: true });
    expect(button.getAttribute("aria-disabled")).toBe("true");
    expect(find(button, "svg").getAttribute("class")).toContain("animate-spin");
    expect(find(button, "svg").getAttribute("class")).toContain("motion-reduce:animate-none");
    // Busy: a second click does nothing.
    button.click();
    expect(answers).toHaveLength(1);

    answers[0]([report("claude", [window("five_hour", 0.61, HOUR)])]);
    await until(() => button.getAttribute("aria-busy") === null);
    expect(find(footer, '[aria-label="5 hour limit: 61% used"]').textContent).toBe("61");
    expect(getUsage.mock.calls.length).toBeGreaterThan(reads);
    expect(find(button, "svg").getAttribute("class")).not.toContain("animate-spin");
  });

  it("keeps the old numbers and says why in a short note when the refresh fails", async () => {
    let fail = false;
    const getUsageLimits = vi.fn((options?: { fresh?: boolean }) =>
      fail && options?.fresh === true
        ? Promise.reject(new Error("the server is busy"))
        : Promise.resolve([report("claude", [window("five_hour", 0.18, HOUR)])]),
    );
    const { host } = await mountApp("/", { api: { getUsageLimits } });
    fail = true;
    find(host, 'footer button[aria-label="Refresh the usage"]').click();
    const status = find(host, 'footer [role="status"]');
    await until(() => status.textContent === "Could not refresh: the server is busy");
    expect(find(host, '[aria-label="5 hour limit: 18% used"]').textContent).toBe("18");
    // No banner: the page shows no alert.
    expect(host.querySelector('[role="alert"]')).toBeNull();
  });

  it("shows nothing for the plan before a runner reported, and keeps the cost and the button", async () => {
    const { host } = await mountApp("/", { api: { getUsageLimits: () => Promise.resolve([]) } });
    const footer = find(host, "footer");
    expect(groups(footer)).toEqual([]);
    expect(footer.textContent).toContain("today ≈ $4.12");
    expect(find(footer, 'button[aria-label="Refresh the usage"]')).toBeTruthy();
  });

  it("always shows the times in the status bar, and drops them first on a narrow phone line", async () => {
    const { host } = await mountApp("/", { api: { getUsageLimits: () => Promise.resolve(two) } });
    const bar = find(host, "footer a[data-usage-link]");
    expect(bar.textContent).toContain("2 h 43");
    expect(bar.querySelector('[class*="hidden"]')).toBeNull();
    expect(bar.parentElement?.className).not.toContain("@container");
    unmountAll();
    const phone = await mountApp("/", {
      width: PHONE,
      api: { getUsageLimits: () => Promise.resolve(two) },
    });
    const line = find(phone.host, "main a[data-usage-link]");
    const time = find(line, '[data-provider="claude"] span.\\@max-\\[620px\\]\\:hidden');
    expect(time.textContent).toBe("2 h 43");
    expect(line.parentElement?.className).toContain("@container");
    expect(line.textContent).toContain("today ≈ $4.12");
  });

  it("is on its own line on a phone, with the same groups", async () => {
    const { host } = await mountApp("/", {
      width: PHONE,
      api: { getUsageLimits: () => Promise.resolve(two) },
    });
    const main = find(host, "main");
    const area = find(main, "a[data-usage-link]").parentElement as HTMLElement;
    expect(area.className).toContain("basis-full");
    expect(groups(area).map((group) => group.dataset.provider)).toEqual(["claude", "codex"]);
    expect(find(area, 'button[aria-label="Refresh the usage"]').closest("a")).toBeNull();
  });
});
