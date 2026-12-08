import { sessionTopic } from "@calin/client/api/socket";
import type { EventBody } from "@calin/client/gen/EventBody";
import type { Item } from "@calin/client/gen/Item";
import { makeEvent, makeSession } from "@calin/client/testing/fixtures";
import { makeGraph, makeTeamMember } from "@calin/client/testing/orchestration";
import { flush } from "solid-js";
import { describe, expect, it } from "vite-plus/test";
import { mountApp, until } from "../../test/app";

const session = makeSession("s1", 1000, { title: "Ship the health check", status: "running" });
const team = [makeTeamMember("s1", { agent_id: "a1", name: "Ship the health check" })];

const command = (id: string, title: string, status: Item["status"]): Item => ({
  id,
  status,
  content: {
    kind: "tool",
    name: "Bash",
    tool_kind: "execute",
    title,
    input: {},
    output: status === "running" ? null : `out of ${title}`,
    locations: [],
  },
});
const text = (id: string, words: string): Item => ({
  id,
  status: "completed",
  content: { kind: "text", text: words },
});

/** A conversation with one finished run of commands, a text, and a way to send what comes next. */
async function openConversation() {
  const { host, socket } = await mountApp("/tasks/s1?agent=a1", {
    sessions: [session],
    api: { getGraph: () => Promise.resolve(makeGraph()), getTeam: () => Promise.resolve(team) },
  });
  await until(() => socket.subscriberCount(sessionTopic("s1")) > 0);
  const topic = sessionTopic("s1");
  let seq = 0;
  const emit = (body: EventBody, agent: string | null = "a1") => {
    socket.emit(topic, { op: "event", topic, event: makeEvent(++seq, body, agent) });
    flush();
  };
  socket.emit(topic, { op: "subscribed", topic, head_seq: 4 });
  emit({ type: "user_message", text: "Check the build" }, null);
  emit({ type: "item_completed", item: command("c1", "cargo check", "completed") });
  emit({ type: "item_completed", item: command("c2", "cargo test", "completed") });
  emit({ type: "item_completed", item: text("t1", "Both pass.") });
  await until(() => host.textContent?.includes("Both pass.") === true);
  return { host, emit };
}

const folds = (host: HTMLElement) =>
  [...host.querySelectorAll<HTMLButtonElement>("main button[aria-expanded]")].filter((button) =>
    (button.textContent ?? "").startsWith("Ran "),
  );
const callRow = (host: HTMLElement, title: string) =>
  [...host.querySelectorAll<HTMLButtonElement>("main button[aria-expanded]")].find((button) =>
    button.textContent?.includes(title),
  ) as HTMLButtonElement;

describe("coming back to a conversation", () => {
  it("draws nothing while the past is replayed, then all of it at once", async () => {
    const { host, socket } = await mountApp("/tasks/s1?agent=a1", {
      sessions: [session],
      api: { getGraph: () => Promise.resolve(makeGraph()), getTeam: () => Promise.resolve(team) },
    });
    await until(() => socket.subscriberCount(sessionTopic("s1")) > 0);
    const topic = sessionTopic("s1");
    const emit = (seq: number, body: EventBody, agent: string | null = "a1") => {
      socket.emit(topic, { op: "event", topic, event: makeEvent(seq, body, agent) });
      flush();
    };
    socket.emit(topic, { op: "subscribed", topic, head_seq: 3 });
    emit(1, { type: "user_message", text: "Check the build" }, null);
    emit(2, { type: "item_completed", item: text("t1", "First answer.") });
    // The replay is not complete: no message is on the page yet.
    expect(host.textContent).not.toContain("Check the build");
    expect(host.textContent).not.toContain("First answer.");
    expect(host.textContent).toContain("Reading the conversation…");
    emit(3, { type: "item_completed", item: text("t2", "Last answer.") });
    await until(() => host.textContent?.includes("Last answer.") === true);
    expect(host.textContent).toContain("Check the build");
    expect(host.textContent).toContain("First answer.");
  });
});

describe("the folded runs of tool calls", () => {
  it("keeps an open run and an open command's output while a later command runs and ends", async () => {
    const { host, emit } = await openConversation();
    const first = folds(host)[0];
    expect(first.textContent).toBe("Ran 2 commands");
    first.click();
    flush();
    callRow(host, "cargo check").click();
    flush();
    expect(host.textContent).toContain("out of cargo check");

    emit({ type: "item_started", item: command("c3", "cargo build", "running") });
    emit({ type: "item_completed", item: command("c3", "cargo build", "completed") });
    emit({ type: "item_started", item: command("c4", "cargo fmt", "running") });

    // The same nodes, still open: nothing was drawn again.
    expect(folds(host)[0]).toBe(first);
    expect(first.getAttribute("aria-expanded")).toBe("true");
    expect(host.textContent).toContain("out of cargo check");
    // The later run still has a command going: its line says for how long.
    const [done, going] = folds(host).map((fold) => fold.textContent ?? "");
    expect(done).toBe("Ran 2 commands");
    expect(going).toMatch(/^Ran 2 commands · Running… /);
  });

  it("keeps a later run open when a command of it asked for a permission that was answered", async () => {
    const { host, emit } = await openConversation();
    emit({ type: "item_started", item: command("c3", "cargo build", "running") });
    const request = {
      id: "p1",
      item_id: "c3",
      tool_name: "Bash",
      title: "cargo build",
      input: {},
      options: [],
    } as unknown as Extract<EventBody, { type: "permission_requested" }>["request"];
    emit({ type: "permission_requested", request });
    emit({ type: "item_started", item: command("c4", "cargo fmt", "running") });
    const later = folds(host).at(-1)!;
    later.click();
    flush();
    expect(later.getAttribute("aria-expanded")).toBe("true");
    emit({
      type: "permission_resolved",
      request_id: "p1",
      decision: "allow",
      by: "user",
      message: null,
    } as unknown as EventBody);
    const open = folds(host).filter((fold) => fold.getAttribute("aria-expanded") === "true");
    // The two commands are one run again, and it is still open.
    expect(open.length).toBe(1);
    expect(open[0]).toBe(folds(host).at(-1));
    expect(callRow(host, "cargo fmt")).toBeDefined();
  });
});

describe("a tool that is still running", () => {
  async function runningSince(msAgo: number) {
    const { host, socket } = await mountApp("/tasks/s1?agent=a1", {
      sessions: [session],
      api: { getGraph: () => Promise.resolve(makeGraph()), getTeam: () => Promise.resolve(team) },
    });
    await until(() => socket.subscriberCount(sessionTopic("s1")) > 0);
    const topic = sessionTopic("s1");
    socket.emit(topic, { op: "subscribed", topic, head_seq: 1 });
    const body: EventBody = {
      type: "item_started",
      item: command("c1", "cargo test", "running"),
    };
    socket.emit(topic, {
      op: "event",
      topic,
      event: { ...makeEvent(1, body, "a1"), ts: Date.now() - msAgo },
    });
    flush();
    await until(() => host.querySelector('[data-part="running-for"]') !== null);
    return host.querySelector('[data-part="running-for"]') as HTMLElement;
  }

  it("shows how long it has run", async () => {
    const row = await runningSince(130_000);
    expect(row.textContent).toBe("Running… 2 min 10 s");
    expect(row.hasAttribute("data-silent")).toBe(false);
  });

  it("turns to the warning colour past the silent threshold", async () => {
    const row = await runningSince(6 * 60_000);
    expect(row.textContent).toBe("Running… 6 min");
    expect(row.style.color).toBe("var(--c-state-question)");
  });
});
