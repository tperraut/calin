import { sessionTopic } from "@calin/client/api/socket";
import type { EventBody } from "@calin/client/gen/EventBody";
import { makeEvent, makeSession } from "@calin/client/testing/fixtures";
import { makeGraph, makeTeamMember } from "@calin/client/testing/orchestration";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, until } from "../../test/app";

const session = makeSession("s1", 1000, { title: "Ship the health check", status: "running" });
const team = [makeTeamMember("s1", { agent_id: "a1", name: "Ship the health check" })];

const REPLY = [
  "# Plan",
  "",
  "> Be **careful**.",
  "",
  "| Name | Count |",
  "|:-----|------:|",
  "| a    | 1     |",
  "",
  "- [x] done",
  "- [ ] todo",
  "",
  "```rust",
  "fn main() {}",
  "```",
  "",
  "```mermaid",
  "graph TD; A-->B",
  "```",
  "",
  "<script>window.hacked = true</script> <img src=x onerror=alert(1)>",
  "[bad](javascript:alert(1)) and [good](https://example.com/ok)",
].join("\n");

async function openConversation() {
  const { host, socket } = await mountApp("/tasks/s1?agent=a1", {
    sessions: [session],
    api: { getGraph: () => Promise.resolve(makeGraph()), getTeam: () => Promise.resolve(team) },
  });
  await until(() => socket.subscriberCount(sessionTopic("s1")) > 0);
  const topic = sessionTopic("s1");
  socket.emit(topic, { op: "subscribed", topic, head_seq: 2 });
  const emit = (seq: number, body: EventBody, agent: string | null) =>
    socket.emit(topic, { op: "event", topic, event: makeEvent(seq, body, agent) });
  emit(1, { type: "user_message", text: "Please **plan** it" }, null);
  emit(
    2,
    {
      type: "item_completed",
      item: { id: "t1", status: "completed", content: { kind: "text", text: REPLY } },
    },
    "a1",
  );
  await until(() => host.querySelector("table") !== null);
  return { host, emit };
}

describe("chat rendering", () => {
  it("renders quotes, tables, task lists and code; shows Mermaid as labelled source", async () => {
    const { host } = await openConversation();
    expect(host.querySelector("blockquote strong")?.textContent).toBe("careful");
    const cells = [...host.querySelectorAll("th, td")].map((cell) => cell.textContent);
    expect(cells).toEqual(["Name", "Count", "a", "1"]);
    expect(host.querySelector("td:last-child")?.className).toContain("text-right");
    const ticks = [...host.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')];
    expect(ticks.map((tick) => tick.checked)).toEqual([true, false]);
    expect(ticks.every((tick) => tick.disabled)).toBe(true);
    // The grammar loads late: the code is coloured once it has.
    await until(
      () => host.querySelector('pre[aria-label="Code, rust"] span[class*="text-code"]') !== null,
    );
    expect(host.textContent).toContain("Mermaid diagram (source)");
    expect(host.querySelector('pre[aria-label="Code, mermaid"]')?.textContent).toBe(
      "graph TD; A-->B",
    );
  });

  it("never injects HTML and links only http(s) addresses", async () => {
    const { host } = await openConversation();
    expect(host.querySelector("script")).toBeNull();
    expect(host.querySelector("img")).toBeNull();
    expect(host.textContent).toContain("<script>window.hacked = true</script>");
    expect((window as unknown as { hacked?: boolean }).hacked).toBeUndefined();
    const hrefs = [...host.querySelectorAll("main a")]
      .map((link) => link.getAttribute("href"))
      .filter((href) => href?.startsWith("http") || href?.startsWith("javascript"));
    expect(hrefs).toEqual(["https://example.com/ok"]);
  });

  it("tints my messages and copies any message as raw Markdown, with a check mark", async () => {
    const writeText = vi.fn(() => Promise.resolve());
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    try {
      const { host } = await openConversation();
      const copies = [...host.querySelectorAll<HTMLButtonElement>('[aria-label="Copy message"]')];
      expect(copies.length).toBe(2);
      const cards = copies.map((copy) => copy.closest<HTMLElement>(".group")!);
      expect(cards[0].hasAttribute("data-own")).toBe(true);
      expect(cards[1].hasAttribute("data-own")).toBe(false);
      copies[0].click();
      await until(() => writeText.mock.calls.length === 1);
      expect(writeText).toHaveBeenLastCalledWith("Please **plan** it");
      await until(() => host.querySelector('[aria-label="Copied"] [data-icon="copied"]') !== null);
      copies[1].click();
      await until(() => writeText.mock.calls.length === 2);
      expect(writeText).toHaveBeenLastCalledWith(REPLY);
    } finally {
      Reflect.deleteProperty(navigator, "clipboard");
    }
  });

  it("notes on my message what it waits for until the agent has it", async () => {
    const { host, emit } = await openConversation();
    const note = () => host.querySelector('[data-part="queued"]')?.textContent ?? null;
    // An old log has no such event: the message reads as delivered.
    expect(note()).toBeNull();
    emit(3, { type: "input_queued", input_id: "e1", until: "next_step" }, null);
    await until(() => note() !== null);
    expect(note()).toBe("Queued: delivered when the agent finishes its current step");
    const card = host.querySelector('[data-part="queued"]')!.closest<HTMLElement>(".group")!;
    expect(card.hasAttribute("data-own")).toBe(true);
    emit(4, { type: "input_handed", input_id: "e1" }, "a1");
    await until(() => note() === null);
  });
});
