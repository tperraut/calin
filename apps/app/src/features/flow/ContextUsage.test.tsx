import { sessionTopic } from "@calin/client/api/socket";
import type { EventBody } from "@calin/client/gen/EventBody";
import type { ContextUsage } from "@calin/client/sessionView";
import { makeEvent, makeSession } from "@calin/client/testing/fixtures";
import { makeGraph, makeTeamMember } from "@calin/client/testing/orchestration";
import { flush } from "solid-js";
import { describe, expect, it } from "vite-plus/test";
import { mountApp, PHONE, until } from "../../test/app";
import { contextRows, contextSize, formatTokens } from "./ContextUsage";

const usage: ContextUsage = {
  used_tokens: 182_000,
  max_tokens: 1_000_000,
  categories: [
    { id: "free_space", name: "Free space", tokens: 785_000, kind: "free" },
    { id: "system_prompt", name: "System prompt", tokens: 3_400, kind: "used" },
    { id: "messages", name: "Messages", tokens: 170_000, kind: "used" },
    { id: "autocompact_buffer", name: "Autocompact buffer", tokens: 33_000, kind: "buffer" },
    { id: "mcp_tools_deferred", name: "MCP tools (deferred)", tokens: 224_000, kind: "deferred" },
    { id: "skills", name: "Skills", tokens: 8_600, kind: "used" },
    { id: "empty", name: "Empty", tokens: 0, kind: "used" },
  ],
  details: [
    { category: "messages", name: "Bash", tokens: 4_000 },
    { category: "messages", name: "Read", tokens: 90_000 },
    { category: "messages", name: "Your messages", tokens: 500 },
  ],
  estimated: false,
};

describe("context figures", () => {
  it("writes tokens in the fewest characters", () => {
    expect(
      [950, 1_000, 3_465, 43_072, 182_000, 258_400, 999_700, 1_000_000, 1_250_000].map(
        formatTokens,
      ),
    ).toEqual(["950", "1k", "3.5k", "43k", "182k", "258k", "1M", "1M", "1.3M"]);
    expect(contextSize(usage)).toBe("182k / 1M");
  });

  it("lists what fills the window largest first, then the buffer and the free space", () => {
    const rows = contextRows(usage);
    expect(rows.map((row) => [row.category.id, row.muted])).toEqual([
      ["messages", false],
      ["skills", false],
      ["system_prompt", false],
      ["autocompact_buffer", true],
      ["free_space", true],
    ]);
    expect(rows[0].details.map((detail) => detail.name)).toEqual(["Read", "Bash", "Your messages"]);
    expect(rows[1].details).toEqual([]);
  });
});

const session = makeSession("s1", 1000, { title: "Ship the health check", status: "running" });
const team = [
  makeTeamMember("s1", { agent_id: "a1", name: "Ship" }),
  makeTeamMember("s2", { agent_id: "a2", name: "API" }),
];
const api = { getGraph: () => Promise.resolve(makeGraph()), getTeam: () => Promise.resolve(team) };
const text = (element: Element | null) => (element?.textContent ?? "").replace(/\s+/g, " ").trim();

/** Presses the header's context button. */
function openContext(host: HTMLElement): void {
  host.querySelector<HTMLElement>('main [aria-label^="Context:"]')?.closest("button")?.click();
  flush();
}

function report(body: Partial<ContextUsage> = {}): EventBody {
  return { type: "context_usage", ...usage, ...body };
}

async function openAgent(path: string, width?: number) {
  const app = await mountApp(path, { sessions: [session], api, width });
  const topic = sessionTopic("s1");
  await until(() => app.socket.subscriberCount(topic) > 0);
  app.socket.emit(topic, { op: "subscribed", topic, head_seq: 1 });
  const emit = (seq: number, body: EventBody, agent: string | null) =>
    app.socket.emit(topic, { op: "event", topic, event: makeEvent(seq, body, agent) });
  return { ...app, emit };
}

describe("an agent's context in its conversation", () => {
  it("shows the ring with its percentage and the size, and nothing before a report", async () => {
    const { host, emit } = await openAgent("/tasks/s1?agent=a1");
    await until(() => text(host).includes("Ship"));
    expect(host.querySelector('[aria-label^="Context:"]')).toBeNull();
    emit(1, report(), "a1");
    await until(() => host.querySelector('[aria-label^="Context:"]') !== null);
    const ring = host.querySelector('main [aria-label^="Context:"]');
    expect(ring?.getAttribute("aria-label")).toBe("Context: 18% used, 182k / 1M tokens");
    expect(text(ring)).toBe("18");
    expect(text(host.querySelector("main"))).toContain("182k / 1M");
  });

  it("opens a popover that lists what uses the context, the details under Messages", async () => {
    const { host, emit } = await openAgent("/tasks/s1?agent=a1");
    emit(1, report(), "a1");
    await until(() => host.querySelector('main [aria-label^="Context:"]') !== null);
    expect(document.querySelector('[role="dialog"][aria-label="Context"]')).toBeNull();
    openContext(host);
    const card = document.querySelector('[role="dialog"][aria-label="Context"]');
    expect(card).not.toBeNull();
    expect(text(card)).toContain("Context");
    // Order of the rows, by name.
    const names = [
      ...(card?.querySelectorAll("li > span:first-child > span:first-child") ?? []),
    ].map(text);
    expect(names).toEqual([
      "Messages",
      "Skills",
      "System prompt",
      "Autocompact buffer",
      "Free space",
    ]);
    expect(text(card)).toContain("Messages170k · 17%Read90kBash4kYour messages500");
    expect(text(card)).not.toContain("deferred");
  });

  it("shows nothing for a subagent", async () => {
    const { host, emit } = await openAgent("/tasks/s1?agent=sub1");
    emit(1, report(), "sub1");
    await until(() => text(host.querySelector("main")).includes("explorer of Ship"));
    expect(host.querySelector('main [aria-label^="Context:"]')).toBeNull();
  });

  it("shows a small ring per agent in the Agents tab, only for those that reported", async () => {
    const { host, emit } = await openAgent("/tasks/s1?panel=agents");
    const panel = () => host.querySelector('[aria-label="Task details"]');
    await until(() => text(panel()).includes("API"));
    expect(panel()?.querySelector('[aria-label^="Context:"]')).toBeNull();
    emit(1, report(), "a1");
    await until(() => panel()?.querySelector('[aria-label^="Context:"]') !== null);
    const rings = [...(panel()?.querySelectorAll('[aria-label^="Context:"]') ?? [])];
    expect(rings.map(text)).toEqual(["18"]);
    expect(text(rings[0].closest("a"))).toContain("Ship");
  });

  it("is a section under the header on a phone", async () => {
    const { host, emit } = await openAgent("/tasks/s1?agent=a1", PHONE);
    emit(1, report(), "a1");
    await until(() => host.querySelector('[aria-label^="Context:"]') !== null);
    openContext(host);
    expect(document.querySelector('[role="dialog"][aria-label="Context"]')).toBeNull();
    const section = host.querySelector('section[aria-label="Context"]');
    expect(text(section)).toContain("Messages170k · 17%");
  });
});

describe("a Codex-like report with no categories", () => {
  it("still shows the size and says it has no breakdown", async () => {
    const { host, emit } = await openAgent("/tasks/s1?agent=a1");
    emit(1, report({ categories: [], details: [] }), "a1");
    await until(() => host.querySelector('main [aria-label^="Context:"]') !== null);
    openContext(host);
    expect(text(document.querySelector('[role="dialog"][aria-label="Context"]'))).toContain(
      "does not say what the context is made of",
    );
  });
});
