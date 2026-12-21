import type { UsageQuery } from "@calin/client/api/http";
import type { TaskMetrics } from "@calin/client/gen/TaskMetrics";
import type { Usage } from "@calin/client/gen/Usage";
import type { UsageSession } from "@calin/client/gen/UsageSession";
import { makeUsage, row, totals } from "@calin/client/testing/integrations";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../../test/app";
import { settle } from "../../test/render";

const DAY = 24 * 60 * 60 * 1000;

const group = (key: string, cost_usd: number) => ({
  key,
  cost_usd,
  tokens_in: cost_usd * 1000,
  tokens_out: cost_usd * 100,
});

/** A week of two groups and what the filters offer. Three days used something. */
function sample(by: Usage["by"] = "day"): Usage {
  const rows = [row("api", 3, "api-name"), row("web", 1, "web-name"), row("", 0.5, "No repo")];
  return makeUsage(by, rows, undefined, {
    previous: totals(3),
    series: {
      bucket: "day",
      keys: [
        { key: "api", label: "api-name", other: false },
        { key: "web", label: "web-name", other: false },
        { key: "~other", label: "Other", other: true },
      ],
      points: [
        { date: "2026-11-10", groups: [group("api", 2), group("web", 1)] },
        { date: "2026-11-11", groups: [group("api", 1)] },
        { date: "2026-11-12", groups: [group("~other", 0.5)] },
        { date: "2026-11-13", groups: [] },
      ],
    },
    options: {
      repos: [
        { value: "api", label: "api-name" },
        { value: "web", label: "web-name" },
        { value: "~", label: "No repo" },
      ],
      runners: [{ value: "claude", label: "claude" }],
      models: [{ value: "opus", label: "opus" }],
      roles: [
        { value: "coder", label: "coder" },
        { value: "planner", label: "planner" },
      ],
    },
  });
}

const detail: UsageSession = {
  id: "api",
  title: "Fix login",
  totals: totals(3),
  roles: [
    {
      role: "planner",
      totals: totals(2),
      agents: [
        {
          agent_id: "a1",
          session_id: "api",
          session_title: "Fix login",
          agent_role: "lead",
          runner: "claude",
          model: "opus",
          totals: totals(2),
        },
      ],
    },
    { role: "coder", totals: totals(1), agents: [] },
  ],
};

async function mountUsage(path = "/settings/usage", width?: number, report = sample) {
  const getUsage = vi.fn((query?: UsageQuery) => Promise.resolve(report(query?.by ?? "day")));
  const getUsageSession = vi.fn(() => Promise.resolve(detail));
  const app = await mountApp(path, { width, api: { getUsage, getUsageSession } });
  // The status bar asks for the day's cost with no grouping; the page always names one.
  const asked = () => getUsage.mock.calls.map(([query]) => query).filter((q) => q?.by);
  await until(() => asked().length > 0 && app.host.querySelector("[role=table]") !== null);
  const buttons = () => [...app.host.querySelectorAll<HTMLButtonElement>("button")];
  const click = async (name: string, within?: string) => {
    const scope = within === undefined ? app.host : group(within);
    const found = [...scope.querySelectorAll<HTMLButtonElement>("button")].find(
      (one) => one.textContent?.trim() === name,
    );
    if (found === undefined) throw new Error(`no button ${name}`);
    found.click();
    await settle();
  };
  const group = (label: string) => {
    const found = app.host.querySelector<HTMLElement>(`[role=group][aria-label="${label}"]`);
    if (found === null) throw new Error(`no group ${label}`);
    return found;
  };
  return { app, getUsage, getUsageSession, asked, buttons, click, group };
}

describe("task comparisons", () => {
  const task: TaskMetrics = {
    tasks: 1,
    sessions: 3,
    tokens_in: 3000,
    tokens_out: 300,
    median_tokens: 3300,
    median_duration_ms: 95000,
    cache_read: 0,
    failed_sessions: 1,
    resumes: 2,
    counter_resets: 1,
    suggestions: 10,
    accepted: 6,
    declined: 1,
    deferred: 3,
    completed: 4,
    failed_compactions: 2,
    observed: 5,
    tool_bytes_before: 800,
    tool_bytes_after: 40,
    retrievals: 0,
  };
  const current = {
    ...task,
    tasks: 3,
    sessions: 5,
    tokens_in: 4500,
    tokens_out: 450,
    median_tokens: 1100,
  };
  const previous = { ...task, cost_usd: 3, median_cost_usd: 3 };
  const values = (scope: Element, label: string) => {
    const row = [...scope.querySelectorAll("tr")].find(
      (one) => one.querySelector("th")?.textContent === label,
    );
    return [...(row?.querySelectorAll("td") ?? [])].map((cell) => cell.textContent);
  };

  it("compares task samples and medians and keeps missing readings distinct from zero", async () => {
    const page = await mountUsage("/settings/usage", PHONE, (by) => ({
      ...sample(by),
      analytics: { current, previous, tasks: [] },
    }));
    expect(page.app.host.textContent).toContain("Codex estimates use OpenAI API rates");
    const panel = page.app.host.querySelector("section[aria-label='Task comparison']")!;
    expect(panel).not.toBeNull();
    expect(values(panel, "Tasks")).toEqual(["3", "1"]);
    expect(values(panel, "Sessions")).toEqual(["5", "3"]);
    expect(values(panel, "Median tokens")).toEqual(["1,100", "3,300"]);
    expect(values(panel, "Median cost")).toEqual(["Unknown", "≈ $3.00"]);
    expect(values(panel, "Median duration")).toEqual(["1 min 35 s", "1 min 35 s"]);
    expect(values(panel, "Cache reads")).toEqual(["0", "0"]);
    expect(values(panel, "Cache writes")).toEqual(["—", "—"]);
    expect(panel.textContent).toContain("both sizes measured in bytes");
    expect(panel.textContent).toContain("same process");
    expect(values(panel, "Retrievals")).toEqual(["0", "0"]);
    expect(values(panel, "Failed sessions")).toEqual(["1", "1"]);
    expect(values(panel, "Failed compactions")).toEqual(["2", "2"]);
    expect(values(panel, "Requested")).toEqual(["6", "6"]);
    expect(values(panel, "Provider-initiated")).toEqual(["5", "5"]);
  });

  it("never presents an incomplete price as a total, share, change or cost chart", async () => {
    const page = await mountUsage("/settings/usage?by=repo", PHONE, (by) => ({
      ...sample(by),
      analytics: { current, previous, tasks: [] },
    }));
    const host = page.app.host;
    for (const label of ["Today", "This period"]) {
      expect(host.querySelector(`section[aria-label="${label}"]`)?.textContent).toContain(
        "Unknown",
      );
    }
    expect(host.querySelector("section[aria-label=Change]")?.textContent).not.toContain("%");
    expect(host.textContent).toContain("Some providers report zero when pricing is unavailable");
    expect(host.textContent).toContain("A counter reset makes the total cost uncertain");
    expect(host.querySelector("svg[data-chart]")?.getAttribute("aria-label")).toMatch(
      /^Tokens per day/,
    );
    const table = host.querySelector("[aria-label=Usage][role=table]");
    expect(table?.textContent).toContain("Cost unknown");
    expect(table?.textContent).not.toMatch(/[$%]/);
  });

  it("explains a provider's unpriced zero without blaming counter resets", async () => {
    const page = await mountUsage("/settings/usage", PHONE, (by) => ({
      ...sample(by),
      totals: totals(0, { sessions: 1, tokens_in: 3000 }),
      analytics: { current: { ...task, counter_resets: 0 }, tasks: [] },
    }));
    const host = page.app.host;
    expect(host.querySelector("section[aria-label='This period']")?.textContent).toContain(
      "Unknown",
    );
    expect(host.textContent).toContain("Pricing is missing for some usage");
    expect(host.textContent).not.toContain("A counter reset makes the total cost uncertain");
  });

  it("unfolds metrics for the matching root and keeps known prices in a mixed period", async () => {
    const page = await mountUsage("/settings/usage?by=task&period=all", undefined, (by) => ({
      ...sample(by),
      analytics: {
        current,
        tasks: [
          { id: "web", title: "web-name", metrics: { ...task, sessions: 1, cost_usd: 1 } },
          { id: "api", title: "api-name", metrics: task },
        ],
      },
    }));
    const host = page.app.host;
    expect(host.querySelector("section[aria-label='Task comparison']")?.textContent).not.toContain(
      "Previous",
    );
    expect(host.querySelector("[aria-label=Usage][role=table]")?.textContent).toContain("≈ $1.00");
    host.querySelector<HTMLButtonElement>("button[aria-label='Roles of api-name']")!.click();
    await until(() => host.querySelector("[aria-label=Roles]") !== null);
    const table = host.querySelector("[aria-label=Usage][role=table]")!;
    expect(values(table, "Sessions")).toEqual(["3"]);
    expect(values(table, "Duration")).toEqual(["1 min 35 s"]);
    expect(values(table, "Requested")).toEqual(["6"]);
    expect(values(table, "Declined")).toEqual(["1"]);
    expect(values(table, "Deferred")).toEqual(["3"]);
    expect(values(table, "Completed")).toEqual(["4"]);
    expect(values(table, "Failed compactions")).toEqual(["2"]);
    expect(values(table, "Provider-initiated")).toEqual(["5"]);
    const outputs = table.querySelector("table[aria-label='Saved outputs']")!;
    expect(outputs).not.toBeNull();
    expect(values(outputs, "Original bytes")).toEqual(["800"]);
    expect(values(outputs, "Delivered bytes")).toEqual(["40"]);
    expect(values(outputs, "Retrievals")).toEqual(["0"]);
    expect(outputs.textContent).not.toMatch(/tokens|\$/i);
    expect(table.textContent).not.toContain("$3.00");
    expect(host.querySelector("[aria-label=Roles]")?.textContent).not.toContain("$");
  });
});

describe("usage page filters", () => {
  it("asks for the period that was just clicked, not the one before", async () => {
    const page = await mountUsage();
    await page.click("30 days", "Period");
    await until(() => page.asked().length > 1);
    expect(page.asked().at(-1)?.from).toBeLessThanOrEqual(Date.now() - 28 * DAY);
    await page.click("Today", "Period");
    await until(() => page.asked().length > 2);
    const today = page.asked().at(-1)!;
    expect(today.to! - today.from!).toBeLessThanOrEqual((25 * DAY) / 24);
    await page.click("All", "Period");
    await until(() => page.asked().length > 3);
    expect(page.asked().at(-1)?.from).toBe(0);
  });

  it("adds, removes and clears chips, and the request carries every one that is on", async () => {
    const page = await mountUsage();
    expect(page.asked().at(-1)?.repo).toEqual([]);
    await page.click("api-name", "Repo");
    await page.click("web-name", "Repo");
    await page.click("coder", "Role");
    await until(() => page.asked().at(-1)?.role?.length === 1);
    expect(page.asked().at(-1)).toMatchObject({ repo: ["api", "web"], role: ["coder"], model: [] });
    // A chip that is on says so, and one click takes it off.
    const chip = [...page.group("Repo").querySelectorAll("button")].find(
      (one) => one.textContent?.trim() === "api-name",
    );
    expect(chip?.getAttribute("aria-pressed")).toBe("true");
    await page.click("api-name", "Repo");
    await until(() => page.asked().at(-1)?.repo?.length === 1);
    expect(page.asked().at(-1)?.repo).toEqual(["web"]);
    // The filters are in the address.
    expect(window.location.search).toContain("repo=web");
    expect(window.location.search).toContain("role=coder");
    await page.click("Clear filters");
    await until(() => page.asked().at(-1)?.role?.length === 0);
    expect(page.asked().at(-1)).toMatchObject({ repo: [], runner: [], model: [], role: [] });
    expect(page.buttons().some((one) => one.textContent === "Clear filters")).toBe(false);
    expect(window.location.search).not.toContain("repo=");
  });

  it("reads the whole view from the address", async () => {
    const page = await mountUsage("/settings/usage?period=30&by=role&measure=tokens&repo=api");
    expect(page.asked()[0]).toMatchObject({ by: "role", repo: ["api"] });
    expect(page.asked()[0]?.from).toBeLessThanOrEqual(Date.now() - 28 * DAY);
    const pressed = (label: string, name: string) =>
      [...page.group(label).querySelectorAll("button")]
        .find((one) => one.textContent?.trim() === name)
        ?.getAttribute("aria-pressed");
    expect(pressed("Period", "30 days")).toBe("true");
    expect(pressed("Group by", "Role")).toBe("true");
    expect(pressed("Measure", "Tokens")).toBe("true");
    expect(pressed("Repo", "api-name")).toBe("true");
  });

  it("keeps the filters apart from the grouping and from the measure", async () => {
    const page = await mountUsage();
    await page.click("api-name", "Repo");
    await page.click("Role", "Group by");
    await until(() => page.asked().at(-1)?.by === "role");
    // The grouping change kept the filter; the filter change kept the grouping.
    expect(page.asked().at(-1)).toMatchObject({ by: "role", repo: ["api"] });
    expect(window.location.search).toContain("by=role");
    const before = page.asked().length;
    await page.click("Tokens", "Measure");
    // The measure is only a way to draw what is there: no new request.
    expect(page.asked().length).toBe(before);
    expect(window.location.search).toContain("measure=tokens");
    expect(page.app.host.querySelector("svg[role=img]")?.getAttribute("aria-label")).toMatch(
      /^Tokens per day/,
    );
  });
});

describe("usage page chart and table", () => {
  it("draws a bar for every day, a legend and a text alternative", async () => {
    const page = await mountUsage();
    const svg = page.app.host.querySelector("svg[role=img]")!;
    expect(svg.querySelectorAll("[data-bar]").length).toBe(4);
    // Day one stacks two groups, day two one, day three the grey "Other", day four none.
    expect(
      [...svg.querySelectorAll("[data-key]")].map((one) => one.getAttribute("data-key")),
    ).toEqual(["api", "web", "api", "~other"]);
    expect(svg.getAttribute("aria-label")).toMatch(
      /^Cost per day, Nov 10 to Nov 13: ≈ \$4\.50 in total/,
    );
    const legend = [...page.app.host.querySelectorAll("[aria-label=Legend] li")].map(
      (one) => one.textContent,
    );
    expect(legend).toEqual(["api-name", "web-name", "Other"]);
  });

  it("shows the exact values of a bar on focus", async () => {
    const page = await mountUsage();
    const bar = page.app.host.querySelector<SVGRectElement>("[data-bar='2026-11-10']")!;
    expect(bar.getAttribute("aria-label")).toBe("Nov 10, 2026: ≈ $3.00");
    bar.dispatchEvent(new FocusEvent("focus"));
    await settle();
    const tip = page.app.host.querySelector("[role=tooltip]")!;
    expect(tip.textContent).toContain("api-name");
    expect(tip.textContent).toContain("≈ $2.00");
    expect(tip.textContent).toContain("web-name");
    expect(tip.textContent).toContain("Total≈ $3.00");
    bar.dispatchEvent(new FocusEvent("blur"));
    await settle();
    expect(page.app.host.querySelector("[role=tooltip]")).toBeNull();
  });

  it("sorts the table by a header and back", async () => {
    const page = await mountUsage("/settings/usage?by=repo");
    const names = () =>
      [...page.app.host.querySelectorAll("[role=table][aria-label=Usage] [role=row]")]
        .slice(1)
        .map((one) => one.querySelector("[role=cell]")?.textContent);
    expect(names()).toEqual(["api-name", "web-name", "No repo"]);
    const header = (name: string) =>
      [...page.app.host.querySelectorAll<HTMLButtonElement>("[role=columnheader] button")].find(
        (one) => one.textContent?.startsWith(name),
      )!;
    header("Cost").click();
    await settle();
    expect(names()).toEqual(["No repo", "web-name", "api-name"]);
    header("Cost").click();
    await settle();
    expect(names()).toEqual(["api-name", "web-name", "No repo"]);
    header("Name").click();
    await settle();
    expect(names()).toEqual(["api-name", "No repo", "web-name"]);
  });

  it("unfolds a task to its roles and a role to its agents, read when asked for", async () => {
    const page = await mountUsage("/settings/usage?by=task&repo=api");
    expect(page.getUsageSession).not.toHaveBeenCalled();
    const toggle = page.app.host.querySelector<HTMLButtonElement>(
      "button[aria-label='Roles of api-name']",
    )!;
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    toggle.click();
    await until(() => page.getUsageSession.mock.calls.length === 1);
    await settle();
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    // Asked for with the page's filters and no grouping of its own.
    expect(page.getUsageSession.mock.calls[0]).toMatchObject([
      "api",
      { repo: ["api"], runner: [] },
    ]);
    const roles = [...page.app.host.querySelectorAll("[aria-label=Roles] > li > button")];
    expect(roles.map((one) => one.textContent)).toEqual([
      expect.stringContaining("planner"),
      expect.stringContaining("coder"),
    ]);
    expect(roles[0]?.getAttribute("aria-expanded")).toBe("false");
    expect(page.app.host.querySelector("[aria-label='Agents of planner']")).toBeNull();
    (roles[0] as HTMLButtonElement).click();
    await settle();
    expect(roles[0]?.getAttribute("aria-expanded")).toBe("true");
    const agents = page.app.host.querySelector("[aria-label='Agents of planner']")!;
    expect(agents.textContent).toContain("Fix login");
    expect(agents.textContent).toContain("lead");
    expect(agents.textContent).toContain("opus");
    // A task row links to the task.
    expect(page.app.host.querySelector("[role=table] a[href='/tasks/api']")?.textContent).toBe(
      "api-name",
    );
    toggle.click();
    await settle();
    expect(page.app.host.querySelector("[aria-label=Roles]")).toBeNull();
  });

  it("says so when nothing was used", async () => {
    const empty = makeUsage("day", [], undefined, { previous: totals(0) });
    const app = await mountApp("/settings/usage", {
      api: { getUsage: () => Promise.resolve(empty) },
    });
    await until(() => app.host.textContent?.includes("Nothing used in this period") === true);
    expect(app.host.querySelector("svg[role=img]")).toBeNull();
  });

  it("starts each runner's plan-limit rows with its mark, a letter when it has none", async () => {
    const windows = [{ name: "five_hour", used: 0.2, resets_at: null, refused: false }];
    const app = await mountApp("/settings/usage", {
      api: {
        getUsage: () => Promise.resolve(sample()),
        getUsageLimits: () =>
          Promise.resolve([
            { runner: "claude", reported_at: 1, windows },
            { runner: "mock", reported_at: 1, windows },
          ]),
      },
    });
    await until(() => app.host.textContent?.includes("Plan limits") === true);
    await until(() => app.host.textContent?.includes("Claude Code · 5-hour window") === true);
    const rows = [...app.host.querySelectorAll("main svg[data-icon]")].map((icon) =>
      icon.getAttribute("data-icon"),
    );
    expect(rows.filter((name) => name === "claude")).toHaveLength(1);
    expect(rows.filter((name) => name === "runner-letter")).toHaveLength(1);
  });

  it("hides the change for All and shows it with an arrow otherwise", async () => {
    const page = await mountUsage();
    const change = () => page.app.host.querySelector("section[aria-label=Change]");
    // 4.5 now against 3 before.
    expect(change()?.textContent).toContain("↑ 50%");
    await page.click("All", "Period");
    await settle();
    expect(change()).toBeNull();
  });
});

describe("usage page on a phone", () => {
  it("lists the groups as cards and keeps the chart in its own box", async () => {
    const page = await mountUsage("/settings/usage?by=repo", PHONE);
    const rows = page.app.host.querySelectorAll("[role=table][aria-label=Usage] [role=row]");
    // The header row stays for assistive technology; the data rows are stacked blocks.
    const cards = [...rows].filter((one) => one.className.includes("flex-col"));
    expect(cards.length).toBe(3);
    expect(
      page.app.host.querySelector("svg[role=img]")?.parentElement?.parentElement?.className,
    ).toContain("overflow-x-auto");
    // Every control is a touch target on a phone.
    const small = [...page.group("Group by").querySelectorAll("button")].filter(
      (one) => !one.className.includes("min-h-11"),
    );
    expect(small).toEqual([]);
  });
});
