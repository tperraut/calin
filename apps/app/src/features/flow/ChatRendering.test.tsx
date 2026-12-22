import type { Api } from "@calin/client/api/http";
import { sessionTopic } from "@calin/client/api/socket";
import type { EventBody } from "@calin/client/gen/EventBody";
import { makeEvent, makeSession } from "@calin/client/testing/fixtures";
import { makeGraph, makeTeamMember } from "@calin/client/testing/orchestration";
import { flush } from "solid-js";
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
  "fn main() {",
  "    run();",
  "}",
  "```",
  "",
  "```mermaid",
  "graph TD; A-->B",
  "```",
  "",
  "<script>window.hacked = true</script> <img src=x onerror=alert(1)>",
  "[bad](javascript:alert(1)) and [good](https://example.com/ok)",
].join("\n");

async function openConversation(api: Partial<Api> = {}) {
  const { host, socket } = await mountApp("/tasks/s1?agent=a1", {
    sessions: [session],
    api: {
      getGraph: () => Promise.resolve(makeGraph()),
      getTeam: () => Promise.resolve(team),
      ...api,
    },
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

  it("draws my own message as Markdown, with text between triple backticks as code", async () => {
    const { host, emit } = await openConversation();
    const text = "Use ```HERE``` in **this**:\n```first line\nsecond line```\n<b>raw</b>";
    emit(3, { type: "user_message", text }, null);
    const mine = () => [...host.querySelectorAll<HTMLElement>("[data-own]")].at(-1)!;
    await until(() => mine().textContent?.includes("HERE") === true);
    expect(mine().querySelector("p code")?.textContent).toBe("HERE");
    expect(mine().querySelector("strong")?.textContent).toBe("this");
    const lines = [...mine().querySelectorAll('pre[aria-label="Code"] code > span')];
    expect(lines.map((line) => line.textContent)).toEqual(["first line", "second line"]);
    expect(mine().textContent).toContain("<b>raw</b>");
    expect(mine().textContent).not.toContain("```");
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

  it("copies each sample separately and still copies whole messages as raw Markdown", async () => {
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
      const samples = [...host.querySelectorAll<HTMLButtonElement>('[aria-label="Copy code"]')];
      expect(samples).toHaveLength(2);
      vi.useFakeTimers();
      samples[0].click();
      await until(() => samples[0].getAttribute("aria-label") === "Copied");
      expect(writeText).toHaveBeenLastCalledWith("fn main() {\n    run();\n}");
      expect(samples[1].getAttribute("aria-label")).toBe("Copy code");
      samples[1].click();
      await until(() => writeText.mock.calls.length === 4);
      expect(writeText).toHaveBeenLastCalledWith("graph TD; A-->B");
      await vi.advanceTimersByTimeAsync(1500);
      flush();
      expect(samples[0].getAttribute("aria-label")).toBe("Copy code");
    } finally {
      vi.useRealTimers();
      Reflect.deleteProperty(navigator, "clipboard");
    }
  });

  it("draws a plan asked as a question as Markdown, takes a long answer, and keeps both formatted", async () => {
    const answerQuestion = vi.fn(() => Promise.resolve());
    const { host, emit } = await openConversation({ answerQuestion });
    const plan = "## Plan\n\n1. Move the **sync**\n2. Pin the actions\n\nApprove?";
    const question = { id: "q1", text: plan, options: ["Approve", "Amend"], gate: false };
    emit(3, { type: "question_asked", question }, "a1");
    await until(() => host.querySelector('[data-part="question"]') !== null);
    const card = () => host.querySelector<HTMLElement>('[data-part="question"]')!;
    // While it waits, the card sits just above the message box, not in the conversation where
    // later messages would push it out of sight; the conversation keeps a line where it was asked.
    const waiting = () => host.querySelector<HTMLElement>('[data-part="waiting"]');
    expect(waiting()?.contains(card())).toBe(true);
    const box0 = host.querySelector('textarea[aria-label^="Message "]')!;
    expect(
      waiting()!.compareDocumentPosition(box0) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    const marker = host.querySelector<HTMLElement>('[data-part="asked-below"]')!;
    expect(marker.textContent).toContain("answer it below");
    expect(marker.closest('[data-part="waiting"]')).toBeNull();
    // A message that arrives after the question does not move the card.
    emit(
      4,
      {
        type: "item_completed",
        item: { id: "t9", status: "completed", content: { kind: "text", text: "Meanwhile…" } },
      },
      "a1",
    );
    await until(() => host.textContent?.includes("Meanwhile…") === true);
    expect(waiting()?.contains(card())).toBe(true);
    // The plan is drawn as the agent's other texts are: a heading as a bold line (a message is
    // not part of the page's outline), a list, bold. No Markdown mark is left as text.
    expect(card().textContent).toContain("Plan");
    expect(card().textContent).not.toContain("##");
    expect(card().textContent).not.toContain("**");
    expect(card().querySelectorAll("ol > li")).toHaveLength(2);
    expect(card().querySelector("strong")?.textContent).toBe("sync");
    // Another answer is a box for several lines: Enter is a new line, Ctrl+Enter sends.
    const box = card().querySelector<HTMLTextAreaElement>('textarea[aria-label="Another answer"]')!;
    expect(box).not.toBeNull();
    const reply = "Approve, with two changes:\n\n- keep `@main` for now\n- **no** Dependabot";
    box.value = reply;
    box.dispatchEvent(new Event("input", { bubbles: true }));
    flush();
    box.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
    expect(answerQuestion).not.toHaveBeenCalled();
    box.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", ctrlKey: true, bubbles: true }));
    await until(() => answerQuestion.mock.calls.length === 1);
    expect(answerQuestion).toHaveBeenLastCalledWith("s1", "q1", { answer: reply });

    // Answered: the question stays as it was drawn, with my answer under it, drawn the same way.
    emit(5, { type: "question_answered", question_id: "q1", answer: reply, by: "user" }, null);
    await until(() => host.querySelector('[data-part="answer"]') !== null);
    // Answered, it is part of the conversation again, where it was asked.
    expect(waiting()).toBeNull();
    expect(host.querySelector('[data-part="asked-below"]')).toBeNull();
    expect(card().querySelectorAll("ol > li")).toHaveLength(2);
    expect(card().textContent).not.toContain("##");
    expect(card().querySelector("textarea")).toBeNull();
    expect(card().querySelectorAll("button").length).toBeLessThanOrEqual(2);
    const mine = card().querySelector<HTMLElement>('[data-part="answer"]')!;
    expect(mine.textContent).toContain("You answered");
    expect(mine.querySelectorAll("ul > li")).toHaveLength(2);
    expect(mine.querySelector("strong")?.textContent).toBe("no");
    expect(mine.querySelector("code")?.textContent).toBe("@main");
  });

  it("asks several questions one at a time, oldest first, with their place", async () => {
    const answerQuestion = vi.fn(() => Promise.resolve());
    const { host, emit } = await openConversation({ answerQuestion });
    const ask = (seq: number, id: string, text: string) =>
      emit(
        seq,
        { type: "question_asked", question: { id, text, options: ["Yes"], gate: false } },
        "a1",
      );
    ask(3, "q1", "First?");
    await until(() => host.querySelector('[data-part="waiting"]') !== null);
    const waiting = () => host.querySelector<HTMLElement>('[data-part="waiting"]')!;
    const place = () => host.querySelector('[data-part="waiting-place"]')?.textContent ?? null;
    // One alone has no place to show.
    expect(place()).toBeNull();
    ask(4, "q2", "Second?");
    ask(5, "q3", "Third?");
    await until(() => place() === "1 of 3");
    expect(waiting().querySelectorAll('[data-part="question"]')).toHaveLength(1);
    expect(waiting().textContent).toContain("First?");
    expect(waiting().textContent).not.toContain("Second?");
    // The conversation still has a line for each one.
    expect(host.querySelectorAll('[data-part="asked-below"]')).toHaveLength(3);
    emit(6, { type: "question_answered", question_id: "q1", answer: "Yes", by: "user" }, null);
    await until(() => place() === "2 of 3");
    expect(waiting().textContent).toContain("Second?");
    emit(7, { type: "question_answered", question_id: "q2", answer: "Yes", by: "user" }, null);
    await until(() => place() === "3 of 3");
    expect(waiting().textContent).toContain("Third?");
    emit(8, { type: "question_answered", question_id: "q3", answer: "Yes", by: "user" }, null);
    await until(() => host.querySelector('[data-part="waiting"]') === null);
    // A new one after that starts a new count.
    ask(9, "q4", "Fourth?");
    await until(() => host.querySelector('[data-part="waiting"]') !== null);
    expect(place()).toBeNull();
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
