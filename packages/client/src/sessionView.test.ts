import { describe, expect, it } from "vite-plus/test";
import type { Agent } from "./gen/Agent";
import type { Event } from "./gen/Event";
import type { EventBody } from "./gen/EventBody";
import type { Item } from "./gen/Item";
import type { PermissionRequest } from "./gen/PermissionRequest";
import type { PullRequest } from "./gen/PullRequest";
import type { SessionStatus } from "./gen/SessionStatus";
import { makePullRequest, makeSessionRepo } from "./testing/fixtures";
import { specGraph } from "./testing/workflows";
import { makeMessage, makeSubagent } from "./testing/orchestration";
import {
  applyEvent,
  applyEvents,
  conversationView,
  emptySessionView,
  mergeRepos,
  type SessionView,
  type TranscriptEntry,
} from "./sessionView";

const SESSION = "s1";
const AGENT = "a1";

describe("conversation snapshots", () => {
  const rows = log(
    { type: "user_message", text: "first" },
    { type: "user_message", text: "second" },
    { type: "user_message", text: "third" },
  );
  const tail = {
    head_seq: 4,
    recent_from: 3,
    prompts: 3,
    questions: 0,
    has_older: true,
    events: [rows[0]!, rows[2]!],
  };
  it("uses the cut even when the last event has no visible effect", () => {
    const view = conversationView(SESSION, tail);
    expect(view.transcript).toHaveLength(2);
    expect(view.contextKeys).toEqual(new Set([view.transcript[0]!.key]));
    expect(view.traffic).toEqual({ prompts: 3, questions: 0 });
    expect(view.seq).toBe(4);
    const live = { ...rows[2]!, id: "fourth", seq: 5 };
    const question = {
      ...live,
      id: "fifth",
      seq: 6,
      body: {
        type: "question_asked" as const,
        question: { id: "q", text: "Continue?", options: ["Yes"], gate: false },
      },
    };
    const result = applyEvents(view, [live, live, question, question]);
    expect(result.view.traffic).toEqual({ prompts: 4, questions: 1 });
    expect(applyEvent(view, { ...rows[2]!, seq: 6 }).outcome).toBe("gap");
    expect(applyEvents(emptySessionView, tail.events).outcome).toBe("gap");
  });
  it("rejects foreign, overlapping, unordered and out-of-range events", () => {
    expect(() => conversationView("other", tail)).toThrow();
    expect(() => conversationView(SESSION, { ...tail, events: rows.toReversed() })).toThrow();
    expect(() => conversationView(SESSION, { ...tail, events: [...rows, ...rows] })).toThrow();
    expect(() => conversationView(SESSION, { ...tail, head_seq: 2 })).toThrow();
  });
});

/** Builds an event log with consecutive `seq`, the way the server writes one. */
function log(...bodies: Array<EventBody | [agentId: string | null, body: EventBody]>): Event[] {
  return bodies.map((entry, index) => {
    const [agentId, body] = Array.isArray(entry) ? entry : [AGENT, entry];
    return {
      id: `e${index + 1}`,
      session_id: SESSION,
      seq: index + 1,
      ts: 1000 + index,
      agent_id: agentId,
      parent_id: null,
      body,
    };
  });
}

function fold(events: Event[], from: SessionView = emptySessionView): SessionView {
  const result = applyEvents(from, events);
  expect(result.outcome).toBe("applied");
  return result.view;
}

it("retains the counts used by Flow even after a queued prompt disappears", () => {
  const view = fold(
    log(
      { type: "user_message", text: "Ship it" },
      { type: "input_withdrawn", input_id: "e1" },
      { type: "question_asked", question: { id: "q", text: "When?", options: [], gate: false } },
    ),
  );
  expect(view.traffic).toEqual({ prompts: 1, questions: 1 });
  expect(view.transcript.some((entry) => entry.kind === "user")).toBe(false);
});

const agent: Agent = {
  id: AGENT,
  session_id: SESSION,
  parent_agent_id: null,
  kind: "process",
  role: "lead",
  runner: "mock",
  model: null,
  native_session_id: null,
  status: "starting",
  cost_usd: 0,
  tokens_in: 0,
  tokens_out: 0,
};

const textItem = (id: string, text: string, status: Item["status"] = "running"): Item => ({
  id,
  status,
  content: { kind: "text", text },
});

const toolItem = (id: string, output: string | null, status: Item["status"] = "running"): Item => ({
  id,
  status,
  content: {
    kind: "tool",
    name: "Bash",
    tool_kind: "execute",
    title: "ls -la",
    input: { command: "ls -la" },
    output,
    locations: [],
  },
});

const request = (id: string, patch: Partial<PermissionRequest> = {}): PermissionRequest => ({
  id,
  tool_name: "Bash",
  tool_kind: "execute",
  title: `run ${id}`,
  input: { command: `run ${id}` },
  item_id: null,
  ...patch,
});

const status = (value: SessionStatus): [null, EventBody] => [
  null,
  { type: "session_status", status: value, reason: null },
];

const kinds = (view: SessionView): string[] => view.transcript.map((entry) => entry.kind);

const items = (view: SessionView): Item[] =>
  view.transcript.flatMap((entry) => (entry.kind === "item" ? [entry.item] : []));

describe("applyEvent", () => {
  it("accumulates text deltas on the item they name", () => {
    const view = fold(
      log(
        { type: "item_started", item: textItem("i1", "") },
        { type: "item_delta", item_id: "i1", delta: { kind: "text", text: "Hel" } },
        { type: "item_delta", item_id: "i1", delta: { kind: "text", text: "lo" } },
      ),
    );
    expect(items(view)).toEqual([textItem("i1", "Hello")]);
    expect(view.seq).toBe(3);
  });

  it("accumulates reasoning deltas and tool output deltas", () => {
    const view = fold(
      log(
        {
          type: "item_started",
          item: { id: "r1", status: "running", content: { kind: "reasoning", text: "" } },
        },
        { type: "item_delta", item_id: "r1", delta: { kind: "reasoning", text: "think " } },
        { type: "item_delta", item_id: "r1", delta: { kind: "reasoning", text: "harder" } },
        { type: "item_started", item: toolItem("t1", null) },
        { type: "item_delta", item_id: "t1", delta: { kind: "output", text: "a\n" } },
        { type: "item_delta", item_id: "t1", delta: { kind: "output", text: "b\n" } },
      ),
    );
    expect(items(view)).toEqual([
      { id: "r1", status: "running", content: { kind: "reasoning", text: "think harder" } },
      toolItem("t1", "a\nb\n"),
    ]);
  });

  it("replaces the accumulated item when it completes, in place", () => {
    const view = fold(
      log(
        { type: "item_started", item: textItem("i1", "") },
        { type: "item_delta", item_id: "i1", delta: { kind: "text", text: "draft" } },
        { type: "item_started", item: textItem("i2", "second") },
        { type: "item_completed", item: textItem("i1", "final text", "completed") },
      ),
    );
    expect(items(view)).toEqual([
      textItem("i1", "final text", "completed"),
      textItem("i2", "second"),
    ]);
    // The row keeps its key and start time, so the list does not reorder or remount.
    expect(view.transcript[0]).toMatchObject({ key: "item:i1", ts: 1000 });
  });

  it("adds an item that completes without having started", () => {
    const view = fold(log({ type: "item_completed", item: textItem("i1", "done", "completed") }));
    expect(items(view)).toEqual([textItem("i1", "done", "completed")]);
  });

  it("ignores duplicates and stale events", () => {
    const events = log(
      { type: "user_message", text: "hi" },
      { type: "item_started", item: textItem("i1", "") },
      { type: "item_delta", item_id: "i1", delta: { kind: "text", text: "once" } },
    );
    const view = fold(events);
    for (const event of events) {
      const again = applyEvent(view, event);
      expect(again.outcome).toBe("duplicate");
      expect(again.view).toBe(view);
    }
    expect(items(view)).toEqual([textItem("i1", "once")]);
  });

  it("reports a gap and leaves the view untouched", () => {
    const events = log(
      { type: "user_message", text: "one" },
      { type: "user_message", text: "two" },
      { type: "user_message", text: "three" },
    );
    const view = fold(events.slice(0, 1));
    const skipped = applyEvent(view, events[2]);
    expect(skipped.outcome).toBe("gap");
    expect(skipped.view).toBe(view);
    expect(view.seq).toBe(1);

    const batch = applyEvents(emptySessionView, [events[0], events[2]]);
    expect(batch.outcome).toBe("gap");
    expect(batch.view.seq).toBe(1);
  });

  it("does not mutate the view it is given", () => {
    const before = fold(
      log(
        { type: "item_started", item: textItem("i1", "a") },
        { type: "plan_updated", entries: [{ content: "step", status: "pending" }] },
      ),
    );
    const frozen = structuredClone(before);
    const next = log(
      { type: "user_message", text: "x" },
      { type: "user_message", text: "x" },
      { type: "item_delta", item_id: "i1", delta: { kind: "text", text: "b" } },
    )[2];
    const after = applyEvent(before, next).view;
    expect(before).toEqual(frozen);
    expect(after).not.toBe(before);
    expect(after.transcript).not.toBe(before.transcript);
  });

  it("replaces the plan with each update", () => {
    const view = fold(
      log(
        { type: "plan_updated", entries: [{ content: "a", status: "in_progress" }] },
        {
          type: "plan_updated",
          entries: [
            { content: "a", status: "completed" },
            { content: "b", status: "in_progress" },
          ],
        },
      ),
    );
    expect(view.plan).toEqual([
      { content: "a", status: "completed" },
      { content: "b", status: "in_progress" },
    ]);
  });

  it("tracks agents, their status and their usage", () => {
    const view = fold(
      log(
        [null, { type: "agent_spawned", agent }],
        { type: "agent_status", status: "running" },
        { type: "usage", cost_usd: 0.01, tokens_in: 100, tokens_out: 20 },
        { type: "usage", cost_usd: 0.03, tokens_in: 250, tokens_out: 60 },
      ),
    );
    expect(view.agents).toEqual([
      { ...agent, status: "running", cost_usd: 0.03, tokens_in: 250, tokens_out: 60 },
    ]);
    // Usage events carry running totals, so the latest one replaces the earlier.
    expect(view.usage).toEqual({ cost_usd: 0.03, tokens_in: 250, tokens_out: 60 });
  });

  it("keeps the running model and transcript intact when the next model changes", () => {
    const view = fold(
      log(
        [null, { type: "agent_spawned", agent }],
        { type: "agent_session", native_session_id: "conv", model: "opus" },
        { type: "model_changed", model: "sonnet" },
        { type: "model_changed", model: null },
      ),
    );
    expect(view.agents[0]?.model).toBe("opus");
    expect(view.transcript).toEqual([]);
  });

  it("records the runner's own conversation id and model on the agent that reports them", () => {
    const other: Agent = { ...agent, id: "a2", model: "haiku" };
    const view = fold(
      log(
        [null, { type: "agent_spawned", agent }],
        [null, { type: "agent_spawned", agent: other }],
        { type: "agent_session", native_session_id: "conv-1", model: "opus" },
        // A runner that does not know its model must not erase the one on record.
        ["a2", { type: "agent_session", native_session_id: "conv-2", model: null }],
      ),
    );
    expect(view.agents).toEqual([
      { ...agent, native_session_id: "conv-1", model: "opus" },
      { ...other, native_session_id: "conv-2", model: "haiku" },
    ]);
    // It is bookkeeping: nothing for the transcript.
    expect(view.transcript).toEqual([]);
    expect(view.seq).toBe(4);
  });

  it("follows a conversation id that changes when the agent is restarted", () => {
    const view = fold(
      log(
        [null, { type: "agent_spawned", agent }],
        { type: "agent_session", native_session_id: "conv-1", model: "opus" },
        { type: "agent_session", native_session_id: "conv-2", model: "sonnet" },
      ),
    );
    expect(view.agents).toEqual([{ ...agent, native_session_id: "conv-2", model: "sonnet" }]);
  });

  it("ignores a conversation id from an agent that was never announced", () => {
    const view = fold(
      log(["ghost", { type: "agent_session", native_session_id: "conv-9", model: "opus" }]),
    );
    expect(view.agents).toEqual([]);
    expect(view.seq).toBe(1);
  });

  it("sums usage across agents and has none before the first usage event", () => {
    expect(emptySessionView.usage).toBeNull();
    const view = fold(
      log(
        ["a1", { type: "usage", cost_usd: 1, tokens_in: 10, tokens_out: 1 }],
        ["a2", { type: "usage", cost_usd: 2, tokens_in: 20, tokens_out: 2 }],
        ["a1", { type: "usage", cost_usd: 3, tokens_in: 30, tokens_out: 3 }],
      ),
    );
    expect(view.usage).toEqual({ cost_usd: 5, tokens_in: 50, tokens_out: 5 });
  });

  it("keeps earlier spend after a counter reset and adds later growth once", () => {
    const view = fold(
      log(
        ["a1", { type: "usage", cost_usd: 2, tokens_in: 100, tokens_out: 20 }],
        ["a1", { type: "usage", cost_usd: 1, tokens_in: 40, tokens_out: 5 }],
        ["a1", { type: "usage", cost_usd: 1.5, tokens_in: 50, tokens_out: 7 }],
      ),
    );
    expect(view.usage).toEqual({ cost_usd: 3.5, tokens_in: 150, tokens_out: 27 });
  });

  it("keeps the newest context report of each agent and ignores one without an agent", () => {
    const report = (used: number): EventBody => ({
      type: "context_usage",
      used_tokens: used,
      max_tokens: 1000,
      categories: [{ id: "messages", name: "Messages", tokens: used, kind: "used" }],
      details: [{ category: "messages", name: "Read", tokens: 5 }],
      estimated: false,
    });
    expect(emptySessionView.contextByAgent).toEqual({});
    const view = fold(
      log(["a1", report(10)], ["a2", report(20)], ["a1", report(30)], [null, report(99)]),
    );
    expect(Object.keys(view.contextByAgent)).toEqual(["a1", "a2"]);
    expect(view.contextByAgent["a1"]?.used_tokens).toBe(30);
    expect(view.contextByAgent["a2"]?.categories[0]?.name).toBe("Messages");
    // It is not part of the cost totals.
    expect(view.usage).toBeNull();
  });

  it("leaves the view as it was for a tool output measure, apart from its seq", () => {
    const before = fold(log(["a1", { type: "usage", cost_usd: 1, tokens_in: 10, tokens_out: 1 }]));
    const after = fold(
      log(
        ["a1", { type: "usage", cost_usd: 1, tokens_in: 10, tokens_out: 1 }],
        [
          "a1",
          {
            type: "tool_output_measured",
            item_id: "toolu_1",
            tool: "Bash",
            model_bytes: 2300,
            bound: { kind: "saved", full: 113858, unit: "bytes" },
          },
        ],
      ),
    );
    expect({ ...after, seq: before.seq }).toEqual(before);
    expect(after.seq).toBe(2);
  });

  it("records session status and its reason", () => {
    const view = fold(
      log(
        [null, { type: "session_status", status: "running", reason: null }],
        [null, { type: "session_status", status: "failed", reason: "runner exited" }],
      ),
    );
    expect(view.status).toBe("failed");
    expect(view.statusReason).toBe("runner exited");
  });

  it("keeps the time automatic resume is armed for until the next status or the setting is off", () => {
    const waiting: [null, EventBody] = [
      null,
      { type: "session_status", status: "waiting", reason: "limit" },
    ];
    const armed: [null, EventBody] = [null, { type: "auto_resume_armed", at: 1_800_000_000_000 }];
    const view = fold(log(waiting, armed));
    expect(view.resumeAt).toBe(1_800_000_000_000);
    const on = fold(log(waiting, armed, [null, { type: "auto_resume_changed", enabled: true }]));
    expect(on.resumeAt).toBe(1_800_000_000_000);
    const off = fold(log(waiting, armed, [null, { type: "auto_resume_changed", enabled: false }]));
    expect(off.resumeAt).toBeNull();
    expect(off.status).toBe("waiting");
    expect(fold(log(waiting, armed, status("running"))).resumeAt).toBeNull();
  });

  it("leaves the view as it is for an advisor change: the session record carries it", () => {
    const changed = fold(
      log(status("running"), [null, { type: "advisor_changed", enabled: true }]),
    );
    // Only the sequence number moved.
    expect({ ...changed, seq: 1 }).toEqual(fold(log(status("running"))));
  });

  it("ignores deltas for an unknown item without throwing", () => {
    const [event] = log({
      type: "item_delta",
      item_id: "ghost",
      delta: { kind: "text", text: "boo" },
    });
    const result = applyEvent(emptySessionView, event);
    expect(result.outcome).toBe("applied");
    expect(result.view.transcript).toEqual([]);
    expect(result.view.seq).toBe(1);
  });

  it("ignores a delta that does not fit its item", () => {
    const view = fold(
      log(
        { type: "item_started", item: textItem("i1", "text") },
        { type: "item_delta", item_id: "i1", delta: { kind: "output", text: "nope" } },
      ),
    );
    expect(items(view)).toEqual([textItem("i1", "text")]);
  });

  it("keeps reasoning out of a text item and text out of a reasoning item", () => {
    const thinking: Item = {
      id: "r1",
      status: "running",
      content: { kind: "reasoning", text: "Hm" },
    };
    const view = fold(
      log(
        { type: "item_started", item: textItem("i1", "text") },
        { type: "item_started", item: thinking },
        { type: "item_delta", item_id: "i1", delta: { kind: "reasoning", text: " why" } },
        { type: "item_delta", item_id: "r1", delta: { kind: "text", text: " said" } },
      ),
    );
    expect(items(view)).toEqual([textItem("i1", "text"), thinking]);
  });

  it("ignores unknown event types and delta kinds, and keeps their place in the sequence", () => {
    const [future, futureDelta, known] = log(
      { type: "user_message", text: "placeholder" },
      { type: "user_message", text: "placeholder" },
      { type: "user_message", text: "still works" },
    );
    // What a newer server could send: shapes this build has no type for.
    const fromTheFuture = {
      ...future,
      body: { type: "pull_request_opened", url: "https://example.test/pr/1" },
    } as unknown as Event;
    const deltaFromTheFuture = {
      ...futureDelta,
      body: { type: "item_delta", item_id: "i1", delta: { kind: "image", url: "x" } },
    } as unknown as Event;
    const started = fold(log({ type: "item_started", item: textItem("i1", "kept") }));
    const shifted = [fromTheFuture, deltaFromTheFuture, known].map((event) => ({
      ...event,
      seq: event.seq + 1,
    }));

    const view = fold(shifted, started);
    expect(view.seq).toBe(4);
    expect(view.transcript.map((entry) => entry.kind)).toEqual(["item", "user"]);
    expect(items(view)).toEqual([textItem("i1", "kept")]);
  });

  it("does not throw on an event with no body", () => {
    const [event] = log({ type: "user_message", text: "x" });
    const broken = { ...event, body: undefined } as unknown as Event;
    expect(applyEvent(emptySessionView, broken)).toMatchObject({ outcome: "applied" });
  });

  it("folds a realistic two-turn session into the expected transcript", () => {
    const events = log(
      [null, { type: "session_status", status: "queued", reason: null }],
      [null, { type: "user_message", text: "List the files, then summarize." }],
      [null, { type: "session_status", status: "preparing", reason: null }],
      [null, { type: "agent_spawned", agent }],
      [null, { type: "session_status", status: "running", reason: null }],
      { type: "agent_status", status: "running" },
      // Turn 1: reasoning, a plan, a tool call, an answer.
      {
        type: "item_started",
        item: { id: "r1", status: "running", content: { kind: "reasoning", text: "" } },
      },
      { type: "item_delta", item_id: "r1", delta: { kind: "reasoning", text: "I should " } },
      { type: "item_delta", item_id: "r1", delta: { kind: "reasoning", text: "look first." } },
      {
        type: "item_completed",
        item: {
          id: "r1",
          status: "completed",
          content: { kind: "reasoning", text: "I should look first." },
        },
      },
      {
        type: "plan_updated",
        entries: [
          { content: "List files", status: "in_progress" },
          { content: "Summarize", status: "pending" },
        ],
      },
      { type: "item_started", item: toolItem("t1", null) },
      { type: "item_delta", item_id: "t1", delta: { kind: "output", text: "README.md\n" } },
      { type: "item_delta", item_id: "t1", delta: { kind: "output", text: "src\n" } },
      { type: "item_completed", item: toolItem("t1", "README.md\nsrc\n", "completed") },
      {
        type: "plan_updated",
        entries: [
          { content: "List files", status: "completed" },
          { content: "Summarize", status: "in_progress" },
        ],
      },
      { type: "item_started", item: textItem("m1", "") },
      { type: "item_delta", item_id: "m1", delta: { kind: "text", text: "There are " } },
      { type: "item_delta", item_id: "m1", delta: { kind: "text", text: "two entries." } },
      { type: "item_completed", item: textItem("m1", "There are two entries.", "completed") },
      { type: "usage", cost_usd: 0.012, tokens_in: 1200, tokens_out: 80 },
      { type: "agent_status", status: "idle" },
      [null, { type: "session_status", status: "review", reason: null }],
      // Turn 2: the user follows up, a tool is declined, the agent errors, then answers.
      [null, { type: "user_message", text: "Now delete src." }],
      [null, { type: "session_status", status: "running", reason: null }],
      { type: "agent_status", status: "running" },
      { type: "item_started", item: toolItem("t2", null) },
      { type: "item_completed", item: toolItem("t2", null, "declined") },
      { type: "error", message: "The tool call was refused by policy." },
      { type: "item_started", item: textItem("m2", "") },
      { type: "item_delta", item_id: "m2", delta: { kind: "text", text: "I was not allowed to." } },
      { type: "item_completed", item: textItem("m2", "I was not allowed to.", "completed") },
      {
        type: "plan_updated",
        entries: [
          { content: "List files", status: "completed" },
          { content: "Summarize", status: "completed" },
        ],
      },
      { type: "usage", cost_usd: 0.02, tokens_in: 2100, tokens_out: 140 },
      { type: "agent_status", status: "idle" },
      [null, { type: "session_status", status: "review", reason: null }],
    );

    const view = fold(events);

    const expected: TranscriptEntry[] = [
      {
        kind: "user",
        key: "event:e2",
        id: "e2",
        ts: 1001,
        text: "List the files, then summarize.",
        attachments: [],
      },
      {
        kind: "item",
        key: "item:r1",
        ts: 1006,
        agentId: AGENT,
        item: {
          id: "r1",
          status: "completed",
          content: { kind: "reasoning", text: "I should look first." },
        },
        interrupted: false,
      },
      {
        kind: "item",
        key: "item:t1",
        ts: 1011,
        agentId: AGENT,
        item: toolItem("t1", "README.md\nsrc\n", "completed"),
        interrupted: false,
      },
      {
        kind: "item",
        key: "item:m1",
        ts: 1016,
        agentId: AGENT,
        item: textItem("m1", "There are two entries.", "completed"),
        interrupted: false,
      },
      {
        kind: "user",
        key: "event:e24",
        id: "e24",
        ts: 1023,
        text: "Now delete src.",
        attachments: [],
      },
      {
        kind: "item",
        key: "item:t2",
        ts: 1026,
        agentId: AGENT,
        item: toolItem("t2", null, "declined"),
        interrupted: false,
      },
      {
        kind: "error",
        key: "event:e29",
        ts: 1028,
        agentId: AGENT,
        message: "The tool call was refused by policy.",
      },
      {
        kind: "item",
        key: "item:m2",
        ts: 1029,
        agentId: AGENT,
        item: textItem("m2", "I was not allowed to.", "completed"),
        interrupted: false,
      },
    ];
    expect(view.transcript).toEqual(expected);
    expect(view.seq).toBe(events.length);
    expect(view.status).toBe("review");
    expect(view.plan.every((entry) => entry.status === "completed")).toBe(true);
    expect(view.agents).toEqual([
      { ...agent, status: "idle", cost_usd: 0.02, tokens_in: 2100, tokens_out: 140 },
    ]);
    expect(view.usage).toEqual({ cost_usd: 0.02, tokens_in: 2100, tokens_out: 140 });

    // Replaying the whole log over the result changes nothing: every event is a duplicate.
    expect(events.every((event) => applyEvent(view, event).outcome === "duplicate")).toBe(true);
    // Folding the log in two halves, as a reconnect does, gives the same view.
    expect(fold(events.slice(20), fold(events.slice(0, 20)))).toEqual(view);
  });
});

describe("repo set", () => {
  it("collects attached repos with the primary one first", () => {
    const view = fold(
      log(
        [null, { type: "repo_attached", repo: makeSessionRepo("web") }],
        [null, { type: "repo_attached", repo: makeSessionRepo("api", { primary: true }) }],
        [null, { type: "repo_attached", repo: makeSessionRepo("docs") }],
      ),
    );
    expect(view.repos.map((repo) => repo.name)).toEqual(["api", "web", "docs"]);
    // The repo set is not a transcript matter.
    expect(view.transcript).toEqual([]);
  });

  it("updates a repo that is attached again, in place", () => {
    const view = fold(
      log(
        [null, { type: "repo_attached", repo: makeSessionRepo("api", { primary: true }) }],
        [null, { type: "repo_attached", repo: makeSessionRepo("web") }],
        [
          null,
          {
            type: "repo_attached",
            repo: makeSessionRepo("api", { primary: true, branch: "calin/fix-login" }),
          },
        ],
      ),
    );
    expect(view.repos).toEqual([
      makeSessionRepo("api", { primary: true, branch: "calin/fix-login" }),
      makeSessionRepo("web"),
    ]);
  });

  it("replaces a read repo attached again in write mode", () => {
    const read = makeSessionRepo("docs", { mode: "read", path: "/clones/docs" });
    const written = makeSessionRepo("docs-2", { repo_id: "repo-docs", name: "docs" });
    const view = fold(
      log(
        [null, { type: "repo_attached", repo: makeSessionRepo("api", { primary: true }) }],
        [null, { type: "repo_attached", repo: read }],
        [null, { type: "repo_attached", repo: written }],
      ),
    );
    expect(view.repos).toEqual([makeSessionRepo("api", { primary: true }), written]);
    expect(mergeRepos([makeSessionRepo("api", { primary: true }), read], [written])).toEqual(
      view.repos,
    );
  });

  it("seeds from the REST record and lets events update it", () => {
    const seed = [makeSessionRepo("api", { primary: true }), makeSessionRepo("web")];
    expect(mergeRepos(seed, [])).toBe(seed);

    const attached = [
      makeSessionRepo("web", { branch: "calin/fix-login" }),
      makeSessionRepo("docs", { mode: "live" }),
    ];
    expect(mergeRepos(seed, attached)).toEqual([
      makeSessionRepo("api", { primary: true }),
      makeSessionRepo("web", { branch: "calin/fix-login" }),
      makeSessionRepo("docs", { mode: "live" }),
    ]);
    // The seed is a signal's value: it must not change under its readers.
    expect(seed).toEqual([makeSessionRepo("api", { primary: true }), makeSessionRepo("web")]);
  });
});

describe("permissions", () => {
  it("puts a request in the transcript where it was asked, pending", () => {
    const view = fold(
      log(
        { type: "item_started", item: textItem("m1", "Let me run the tests.", "completed") },
        { type: "permission_requested", request: request("p1") },
        { type: "item_started", item: textItem("m2", "Meanwhile…") },
      ),
    );
    expect(kinds(view)).toEqual(["item", "permission", "item"]);
    expect(view.transcript[1]).toEqual({
      kind: "permission",
      key: "permission:p1",
      ts: 1001,
      agentId: AGENT,
      request: request("p1"),
      outcome: { state: "pending" },
    });
    expect(view.pendingPermissions).toEqual([
      { request: request("p1"), agentId: AGENT, ts: 1001, seq: 2 },
    ]);
  });

  it("lists every pending request of the session, oldest first", () => {
    const view = fold(
      log(
        ["a1", { type: "permission_requested", request: request("p1") }],
        ["a2", { type: "permission_requested", request: request("p2") }],
        ["a1", { type: "permission_requested", request: request("p3") }],
        [
          "a2",
          {
            type: "permission_resolved",
            request_id: "p2",
            decision: "allow",
            by: "user",
            message: null,
          },
        ],
      ),
    );
    expect(view.pendingPermissions.map((one) => one.request.id)).toEqual(["p1", "p3"]);
    // The list is exactly the transcript's pending rows.
    const pendingRows = view.transcript.flatMap((entry) =>
      entry.kind === "permission" && entry.outcome.state === "pending" ? [entry.request.id] : [],
    );
    expect(pendingRows).toEqual(["p1", "p3"]);
  });

  it("records who allowed or denied a request, and why, in place", () => {
    const view = fold(
      log(
        { type: "permission_requested", request: request("p1") },
        { type: "permission_requested", request: request("p2") },
        { type: "permission_requested", request: request("p3") },
        {
          type: "permission_resolved",
          request_id: "p1",
          decision: "allow",
          by: "user",
          message: null,
        },
        {
          type: "permission_resolved",
          request_id: "p2",
          decision: "deny",
          by: "user",
          message: "Not on main.",
        },
        {
          type: "permission_resolved",
          request_id: "p3",
          decision: "allow",
          by: "policy",
          message: null,
        },
      ),
    );
    const outcomes = view.transcript.map((entry) =>
      entry.kind === "permission" ? entry.outcome : undefined,
    );
    expect(outcomes).toEqual([
      { state: "resolved", decision: "allow", by: "user", message: null },
      { state: "resolved", decision: "deny", by: "user", message: "Not on main." },
      { state: "resolved", decision: "allow", by: "policy", message: null },
    ]);
    expect(view.transcript.map((entry) => entry.key)).toEqual([
      "permission:p1",
      "permission:p2",
      "permission:p3",
    ]);
    expect(view.pendingPermissions).toEqual([]);
  });

  it("ignores an answer to a request it never saw", () => {
    const before = fold(log({ type: "permission_requested", request: request("p1") }));
    const [, answer] = log(
      { type: "user_message", text: "placeholder" },
      {
        type: "permission_resolved",
        request_id: "ghost",
        decision: "deny",
        by: "policy",
        message: null,
      },
    );
    const after = applyEvent(before, answer).view;
    expect(after.transcript).toBe(before.transcript);
    expect(after.pendingPermissions).toBe(before.pendingPermissions);
    expect(after.seq).toBe(2);
  });

  it.each(["review", "shipping", "failed", "cancelled", "done"] as const)(
    "lets unanswered requests lapse when the session goes to %s",
    (ended) => {
      const view = fold(
        log(
          status("waiting"),
          { type: "permission_requested", request: request("p1") },
          status(ended),
        ),
      );
      expect(view.pendingPermissions).toEqual([]);
      expect(view.transcript[0]).toMatchObject({
        kind: "permission",
        outcome: { state: "lapsed", message: null },
      });
    },
  );

  const expired: EventBody = {
    type: "permission_resolved",
    request_id: "p1",
    decision: "deny",
    by: "expired",
    message: "The turn ended.",
  };

  it("reads an expired request as no longer needed, not as a refusal", () => {
    const view = fold(
      log(
        status("running"),
        { type: "permission_requested", request: request("p1") },
        status("waiting"),
        expired,
        status("review"),
      ),
    );
    expect(view.transcript[0]).toMatchObject({
      kind: "permission",
      outcome: { state: "lapsed", message: "The turn ended." },
    });
    expect(view.pendingPermissions).toEqual([]);
  });

  it("reads it the same way when the expiry arrives after the turn is over", () => {
    const view = fold(
      log(
        status("waiting"),
        { type: "permission_requested", request: request("p1") },
        status("cancelled"),
        expired,
      ),
    );
    expect(view.transcript[0]).toMatchObject({
      kind: "permission",
      outcome: { state: "lapsed", message: "The turn ended." },
    });
  });

  it("takes a denial by policy at its word, whatever the session is doing", () => {
    // `policy` only ever means the permission mode answered: no guessing from the status.
    const denied: EventBody = { ...expired, by: "policy", message: "Edits are denied here." };
    for (const before of ["running", "waiting"] as const) {
      const view = fold(
        log(status(before), { type: "permission_requested", request: request("p1") }, denied),
      );
      expect(view.transcript[0]).toMatchObject({
        kind: "permission",
        outcome: {
          state: "resolved",
          decision: "deny",
          by: "policy",
          message: "Edits are denied here.",
        },
      });
    }
  });

  it("keeps a denial by the reader a denial, even while the session waits", () => {
    const view = fold(
      log(
        status("waiting"),
        { type: "permission_requested", request: request("p1") },
        { ...expired, by: "user", message: "No." },
      ),
    );
    expect(view.transcript[0]).toMatchObject({
      kind: "permission",
      outcome: { state: "resolved", decision: "deny", by: "user", message: "No." },
    });
  });

  it("replaces a request asked again in place, and keeps it pending as the newest", () => {
    const view = fold(
      log(
        { type: "permission_requested", request: request("p1") },
        { type: "permission_requested", request: request("p2") },
        { type: "permission_requested", request: request("p1", { title: "run p1 again" }) },
      ),
    );
    expect(view.transcript.map((entry) => entry.key)).toEqual(["permission:p1", "permission:p2"]);
    expect(view.transcript[0]).toMatchObject({
      ts: 1002,
      request: request("p1", { title: "run p1 again" }),
    });
    expect(view.pendingPermissions.map((one) => [one.request.id, one.seq])).toEqual([
      ["p2", 2],
      ["p1", 3],
    ]);
  });

  it("lapses only what is still pending when the turn ends, in rows and in cards", () => {
    const resolved = (id: string): EventBody => ({
      type: "permission_resolved",
      request_id: id,
      decision: "allow",
      by: "user",
      message: null,
    });
    const view = fold(
      log(
        status("running"),
        { type: "permission_requested", request: request("p1") },
        resolved("p1"),
        { type: "permission_requested", request: request("p2") },
        { type: "item_started", item: toolItem("t1", "ok", "completed") },
        { type: "permission_requested", request: request("p3", { item_id: "t1" }) },
        resolved("p3"),
        { type: "permission_requested", request: request("p4", { item_id: "t1" }) },
        { type: "item_started", item: toolItem("t2", "ok", "completed") },
        status("review"),
      ),
    );
    const outcomes = view.transcript.map((entry) =>
      entry.kind === "permission"
        ? [entry.request.id, entry.outcome.state]
        : entry.kind === "item"
          ? [
              entry.item.id,
              entry.interrupted,
              entry.permissions?.map((one) => [one.request.id, one.outcome.state]),
            ]
          : [entry.kind],
    );
    expect(outcomes).toEqual([
      ["p1", "resolved"],
      ["p2", "lapsed"],
      [
        "t1",
        false,
        [
          ["p3", "resolved"],
          ["p4", "lapsed"],
        ],
      ],
      ["t2", false, undefined],
    ]);
    expect(view.pendingPermissions).toEqual([]);
  });

  it("leaves the view as it is when the turn ends with nothing open", () => {
    const before = fold(
      log(status("running"), { type: "item_started", item: toolItem("t1", "ok", "completed") }),
    );
    const [ended] = log(status("review"));
    const after = applyEvent(before, { ...ended, seq: before.seq + 1 }).view;
    expect(after.transcript).toBe(before.transcript);
    expect(after.pendingPermissions).toBe(before.pendingPermissions);
  });

  it("keeps requests pending through running and waiting", () => {
    const view = fold(
      log(
        status("running"),
        { type: "permission_requested", request: request("p1") },
        status("waiting"),
        status("running"),
      ),
    );
    expect(view.pendingPermissions.map((one) => one.request.id)).toEqual(["p1"]);
  });
});

describe("interrupted items", () => {
  const interrupted = (view: SessionView): Array<[string, boolean]> =>
    view.transcript.flatMap((entry): Array<[string, boolean]> =>
      entry.kind === "item" ? [[entry.item.id, entry.interrupted]] : [],
    );

  it.each(["review", "failed", "cancelled"] as const)(
    "marks what was still running when the session goes to %s",
    (ended) => {
      const view = fold(
        log(
          status("running"),
          { type: "item_started", item: toolItem("t1", "ok", "completed") },
          { type: "item_started", item: toolItem("t2", null) },
          { type: "item_started", item: textItem("m1", "Half a sen") },
          status(ended),
        ),
      );
      expect(interrupted(view)).toEqual([
        ["t1", false],
        ["t2", true],
        ["m1", true],
      ]);
      // The item itself is untouched: what the wire said stays what the wire said.
      expect(items(view)[1]).toEqual(toolItem("t2", null));
    },
  );

  it("does not mark items while the session is running or waiting", () => {
    const view = fold(
      log(
        status("running"),
        { type: "item_started", item: toolItem("t1", null) },
        status("waiting"),
        status("running"),
      ),
    );
    expect(interrupted(view)).toEqual([["t1", false]]);
  });

  it("stays interrupted when the session continues, until the item itself reports", () => {
    const stopped = fold(
      log(
        status("running"),
        { type: "item_started", item: toolItem("t1", null) },
        status("cancelled"),
        [null, { type: "user_message", text: "carry on" }],
        status("running"),
        { type: "item_started", item: toolItem("t2", null) },
      ),
    );
    expect(interrupted(stopped)).toEqual([
      ["t1", true],
      ["t2", false],
    ]);

    const [late] = log({ type: "item_completed", item: toolItem("t1", "done", "completed") });
    const finished = applyEvent(stopped, { ...late, seq: stopped.seq + 1 }).view;
    expect(interrupted(finished)).toEqual([
      ["t1", false],
      ["t2", false],
    ]);
  });
});

describe("changed files", () => {
  const change = (
    path: string,
    op: "create" | "edit" | "delete" | "rename",
    sessionRepoId: string | null = "sr1",
  ): EventBody => ({ type: "file_changed", session_repo_id: sessionRepoId, path, op });

  it("keeps one entry per file with its last operation, and counts every change", () => {
    const view = fold(
      log(
        change("src/main.rs", "create"),
        change("README.md", "edit"),
        change("src/main.rs", "edit"),
        change("README.md", "edit", "sr2"),
        change("README.md", "delete"),
      ),
    );
    expect(view.changedFiles.map((file) => [file.sessionRepoId, file.path, file.op])).toEqual([
      ["sr1", "src/main.rs", "edit"],
      ["sr1", "README.md", "delete"],
      ["sr2", "README.md", "edit"],
    ]);
    expect(view.changesRevision).toBe(5);
    // File changes are for the Changes panel, not the transcript.
    expect(view.transcript).toEqual([]);
  });

  it("goes up by exactly one per change, and not at all for other events", () => {
    const events = log(
      change("a.txt", "create"),
      { type: "user_message", text: "hi" },
      change("a.txt", "edit"),
      change("a.txt", "edit"),
    );
    const revisions: number[] = [];
    let view = emptySessionView;
    for (const event of events) {
      view = applyEvent(view, event).view;
      revisions.push(view.changesRevision);
    }
    expect(revisions).toEqual([1, 1, 2, 3]);
  });

  it("tells the agent's changes from the reader's own saves", () => {
    const view = fold(
      log(
        ["a1", change("by-agent.ts", "edit")],
        [null, change("by-you.ts", "edit")],
        ["a1", change("/tmp/scratch.txt", "create", null)],
      ),
    );
    expect(view.changedFiles).toEqual([
      {
        key: "sr1\nby-agent.ts",
        sessionRepoId: "sr1",
        path: "by-agent.ts",
        op: "edit",
        by: "agent",
        agentId: "a1",
        ts: 1000,
        revision: 1,
      },
      {
        key: "sr1\nby-you.ts",
        sessionRepoId: "sr1",
        path: "by-you.ts",
        op: "edit",
        by: "user",
        agentId: null,
        ts: 1001,
        revision: 2,
      },
      {
        key: "\n/tmp/scratch.txt",
        sessionRepoId: null,
        path: "/tmp/scratch.txt",
        op: "create",
        by: "agent",
        agentId: "a1",
        ts: 1002,
        revision: 3,
      },
    ]);
  });
});

describe("a permission request that names its tool call", () => {
  const asks = (view: SessionView, itemId: string) => {
    const entry = view.transcript.find((one) => one.key === `item:${itemId}`);
    return entry?.kind === "item" ? entry.permissions : undefined;
  };
  const started = { type: "item_started", item: toolItem("t1", null) } as const;
  const asked = {
    type: "permission_requested",
    request: request("p1", { item_id: "t1" }),
  } as const;
  const answer = (
    by: "user" | "policy" | "expired",
    decision: "allow" | "deny",
    message: string | null = null,
  ): EventBody => ({ type: "permission_resolved", request_id: "p1", decision, by, message });

  it("goes into that call's card instead of a row of its own, and still waits in the bar", () => {
    const view = fold(log(started, asked));
    expect(kinds(view)).toEqual(["item"]);
    expect(asks(view, "t1")).toEqual([
      { request: request("p1", { item_id: "t1" }), outcome: { state: "pending" }, ts: 1001 },
    ]);
    expect(view.pendingPermissions.map((one) => one.request.id)).toEqual(["p1"]);
  });

  it.each([
    [
      "allowed by the reader",
      answer("user", "allow"),
      { state: "resolved", decision: "allow", by: "user", message: null },
    ],
    [
      "denied by the reader, with the reason",
      answer("user", "deny", "Not on main."),
      { state: "resolved", decision: "deny", by: "user", message: "Not on main." },
    ],
    [
      "allowed by policy",
      answer("policy", "allow"),
      { state: "resolved", decision: "allow", by: "policy", message: null },
    ],
    [
      "expired",
      answer("expired", "deny", "the turn ended"),
      { state: "lapsed", message: "the turn ended" },
    ],
  ])("records the outcome in the card: %s", (_name, resolution, outcome) => {
    const view = fold(log(started, asked, resolution));
    expect(kinds(view)).toEqual(["item"]);
    expect(asks(view, "t1")?.map((one) => one.outcome)).toEqual([outcome]);
    expect(view.pendingPermissions).toEqual([]);
  });

  it("keeps the outcome when the call then completes, and through its output", () => {
    const view = fold(
      log(
        started,
        asked,
        answer("user", "allow"),
        { type: "item_delta", item_id: "t1", delta: { kind: "output", text: "ok\n" } },
        { type: "item_completed", item: toolItem("t1", "ok\n", "completed") },
      ),
    );
    expect(items(view)).toEqual([toolItem("t1", "ok\n", "completed")]);
    expect(asks(view, "t1")?.map((one) => one.outcome.state)).toEqual(["resolved"]);
  });

  it("lapses in the card when the turn ends unanswered, and takes the server's note after", () => {
    const ended = fold(log(started, asked, status("review")));
    expect(asks(ended, "t1")?.map((one) => one.outcome)).toEqual([
      { state: "lapsed", message: null },
    ]);
    expect(ended.pendingPermissions).toEqual([]);
    expect(ended.transcript[0]).toMatchObject({ interrupted: true });

    const noted = fold(log(started, asked, status("review"), answer("expired", "deny", "stopped")));
    expect(asks(noted, "t1")?.map((one) => one.outcome)).toEqual([
      { state: "lapsed", message: "stopped" },
    ]);
  });

  it("keeps a row of its own when it names no call, a call it never saw, or one that is no tool", () => {
    const view = fold(
      log(
        { type: "item_started", item: textItem("m1", "Hello") },
        { type: "permission_requested", request: request("p1") },
        { type: "permission_requested", request: request("p2", { item_id: "ghost" }) },
        { type: "permission_requested", request: request("p3", { item_id: "m1" }) },
      ),
    );
    expect(kinds(view)).toEqual(["item", "permission", "permission", "permission"]);
    expect(asks(view, "m1")).toBeUndefined();
  });

  it("goes into the call it names wherever that call stands, and only that one", () => {
    const view = fold(
      log({ type: "item_started", item: toolItem("t0", null) }, started, asked, {
        type: "permission_requested",
        request: request("p2"),
      }),
    );
    expect(kinds(view)).toEqual(["item", "item", "permission"]);
    expect(asks(view, "t0")).toBeUndefined();
    expect(asks(view, "t1")?.map((one) => one.request.id)).toEqual(["p1"]);
  });

  it("answers the row that shows a request, not a call that came after it", () => {
    const view = fold(
      log(
        { type: "permission_requested", request: request("p1") },
        started,
        answer("user", "allow"),
      ),
    );
    expect(view.transcript[0]).toMatchObject({
      kind: "permission",
      outcome: { state: "resolved", decision: "allow", by: "user" },
    });
    expect(asks(view, "t1")).toBeUndefined();
  });

  it("moves into the card when its call arrives after it", () => {
    const early = log(asked, started);
    const view = fold(early);
    expect(kinds(view)).toEqual(["item"]);
    expect(asks(view, "t1")).toEqual([
      { request: request("p1", { item_id: "t1" }), outcome: { state: "pending" }, ts: 1000 },
    ]);
    const answered = fold(log(asked, started, answer("user", "deny", "No.")));
    expect(asks(answered, "t1")?.map((one) => one.outcome.state)).toEqual(["resolved"]);
  });

  it("holds several requests for one call, each with its own outcome, and replaces a repeat", () => {
    const second = {
      type: "permission_requested",
      request: request("p2", { item_id: "t1" }),
    } as const;
    const view = fold(log(started, asked, second, asked, answer("user", "allow")));
    expect(asks(view, "t1")?.map((one) => [one.request.id, one.outcome.state])).toEqual([
      ["p2", "pending"],
      ["p1", "resolved"],
    ]);
    expect(view.pendingPermissions.map((one) => one.request.id)).toEqual(["p2"]);
  });

  it("does not mutate the view it is given", () => {
    const before = fold(log(started, asked));
    const snapshot = structuredClone(before);
    applyEvent(before, {
      ...log(answer("user", "allow"))[0],
      seq: before.seq + 1,
    });
    expect(before).toEqual(snapshot);
  });
});

describe("a repo attached while the session is under way", () => {
  const attach = (name: string, agentId: string | null = null): [string | null, EventBody] => [
    agentId,
    { type: "repo_attached", repo: makeSessionRepo(name) },
  ];
  const repoRows = (view: SessionView) =>
    view.transcript.flatMap((entry) =>
      entry.kind === "repo" ? [[entry.repo.name, entry.by, entry.agentId]] : [],
    );

  it("is not a transcript row while the session is being prepared", () => {
    const view = fold(
      log(
        status("queued"),
        [null, { type: "user_message", text: "Fix it" }],
        status("preparing"),
        attach("api"),
        attach("web"),
      ),
    );
    expect(view.turnStarted).toBe(false);
    expect(repoRows(view)).toEqual([]);
    expect(view.repos.map((repo) => repo.name)).toEqual(["api", "web"]);
  });

  it("is a row once the first turn began, saying who attached it", () => {
    const view = fold(
      log(
        status("preparing"),
        attach("api"),
        status("running"),
        [null, { type: "agent_spawned", agent }],
        attach("web"),
        attach("docs", AGENT),
      ),
    );
    expect(view.turnStarted).toBe(true);
    expect(repoRows(view)).toEqual([
      ["web", "user", null],
      ["docs", "agent", AGENT],
    ]);
    expect(view.transcript.at(-1)).toEqual({
      kind: "repo",
      key: "event:e6",
      ts: 1005,
      repo: makeSessionRepo("docs"),
      by: "agent",
      agentId: AGENT,
    });
    expect(view.repos.map((repo) => repo.name)).toEqual(["api", "web", "docs"]);
  });

  it("stays a row through review and a later turn, and counts a first item as the turn having begun", () => {
    const later = fold(log(status("running"), status("review"), attach("web"), status("running")));
    expect(repoRows(later)).toEqual([["web", "user", null]]);

    const fromItem = fold(
      log({ type: "item_started", item: textItem("m1", "Hi") }, attach("web", AGENT)),
    );
    expect(repoRows(fromItem)).toEqual([["web", "agent", AGENT]]);
  });

  it("counts the turn as begun still once that first item completes", () => {
    const view = fold(
      log(
        { type: "item_started", item: textItem("m1", "Hi") },
        { type: "item_completed", item: textItem("m1", "Hi", "completed") },
        attach("web"),
      ),
    );
    expect(repoRows(view)).toEqual([["web", "user", null]]);
  });

  it("is not news when the session already has the repo", () => {
    const view = fold(
      log(status("preparing"), attach("api"), status("running"), attach("web"), [
        null,
        { type: "repo_attached", repo: makeSessionRepo("api", { branch: "calin/fix" }) },
      ]),
    );
    expect(repoRows(view)).toEqual([["web", "user", null]]);
    expect(view.repos.find((repo) => repo.name === "api")?.branch).toBe("calin/fix");
  });
});

describe("pull requests", () => {
  const opened = (repo: string, number: number, patch: Partial<PullRequest> = {}): EventBody => ({
    type: "pull_request_opened",
    pull_request: makePullRequest(repo, number, patch),
  });
  const updated = (repo: string, number: number, patch: Partial<PullRequest> = {}): EventBody => ({
    type: "pull_request_updated",
    pull_request: makePullRequest(repo, number, patch),
  });
  const rows = (view: SessionView) =>
    view.transcript.flatMap((entry) =>
      entry.kind === "pull_request"
        ? [`#${entry.pullRequest.number} ${entry.what} (${entry.pullRequest.session_repo_id})`]
        : [],
    );

  it("starts with none", () => {
    expect(emptySessionView.pullRequests).toEqual([]);
  });

  it("inserts the pull request of each repo as it is opened, in the order they came", () => {
    const view = fold(log(status("review"), opened("web", 7), opened("api", 12)));
    expect(view.pullRequests).toEqual([makePullRequest("web", 7), makePullRequest("api", 12)]);
  });

  it("replaces a repo's pull request with each update, always the full value, and keeps its place", () => {
    const view = fold(
      log(
        opened("api", 12, { state: "draft" }),
        opened("web", 7, { state: "draft" }),
        updated("api", 12, { state: "open", checks: "pending", updated_at: 2000 }),
        updated("api", 12, { state: "open", checks: "failing", updated_at: 3000 }),
      ),
    );
    expect(view.pullRequests).toEqual([
      makePullRequest("api", 12, { state: "open", checks: "failing", updated_at: 3000 }),
      makePullRequest("web", 7, { state: "draft" }),
    ]);
  });

  it("keeps one pull request per repo: another one opened for it takes its place", () => {
    const view = fold(log(opened("api", 12, { state: "closed" }), opened("api", 13)));
    expect(view.pullRequests).toEqual([makePullRequest("api", 13)]);
  });

  it("takes an update for a pull request it never saw opened", () => {
    const view = fold(log(updated("api", 12, { checks: "passing" })));
    expect(view.pullRequests).toEqual([makePullRequest("api", 12, { checks: "passing" })]);
    expect(rows(view)).toEqual([]);
  });

  it("says in the transcript when one is opened, and when it is merged or closed, and nothing else", () => {
    const view = fold(
      log(
        status("review"),
        opened("api", 12, { state: "draft" }),
        opened("web", 7, { state: "draft" }),
        status("shipping"),
        updated("api", 12, { state: "draft", checks: "pending" }),
        updated("api", 12, { state: "open", checks: "failing" }),
        updated("api", 12, { state: "open", checks: "passing", review: "approved" }),
        updated("api", 12, { state: "merged", checks: "passing", review: "approved" }),
        updated("web", 7, { state: "closed" }),
        status("done"),
      ),
    );
    expect(rows(view)).toEqual([
      "#12 opened (api)",
      "#7 opened (web)",
      "#12 merged (api)",
      "#7 closed (web)",
    ]);
    // Only these rows: a pull request event is never a message of its own.
    expect(view.transcript).toHaveLength(4);
    const [row] = view.transcript;
    expect(row).toMatchObject({
      kind: "pull_request",
      key: "pull_request:api:12:opened",
      ts: 1001,
      what: "opened",
      pullRequest: makePullRequest("api", 12, { state: "draft" }),
    });
  });

  it("does not say it twice when shipping again announces the same pull request, or an update repeats", () => {
    const first = log(
      opened("api", 12),
      updated("api", 12, { checks: "pending" }),
      // Shipping again: the open pull request of the branch is found, and announced.
      opened("api", 12, { checks: "pending" }),
      updated("api", 12, { state: "merged" }),
      updated("api", 12, { state: "merged", review: "approved" }),
    );
    const view = fold(first);
    expect(rows(view)).toEqual(["#12 opened (api)", "#12 merged (api)"]);

    // A replay delivers what was already applied: nothing is added, the view is the same one.
    const replayed = applyEvents(view, first);
    expect(replayed.view).toBe(view);
    expect(rows(replayed.view)).toEqual(["#12 opened (api)", "#12 merged (api)"]);
  });

  it("says both at once for a pull request found already merged", () => {
    expect(rows(fold(log(opened("api", 12, { state: "merged" }))))).toEqual([
      "#12 opened (api)",
      "#12 merged (api)",
    ]);
  });

  it("keeps a state, a check result or a review this build has no name for", () => {
    const strange = {
      ...makePullRequest("api", 12),
      state: "queued",
      checks: "skipped",
      review: "dismissed",
      merge_queue_position: 3,
    } as unknown as PullRequest;
    const view = fold(
      log(
        { type: "pull_request_opened", pull_request: strange },
        { type: "user_message", text: "x" },
      ),
    );
    expect(view.pullRequests).toEqual([strange]);
    expect(rows(view)).toEqual(["#12 opened (api)"]);
    expect(view.seq).toBe(2);
  });

  it("ignores a pull request event that names no pull request, and keeps its place in the sequence", () => {
    const [broken, next] = log({ type: "pull_request_updated" } as unknown as EventBody, {
      type: "user_message",
      text: "still works",
    });
    const view = fold([broken, next]);
    expect(view.pullRequests).toEqual([]);
    expect(view.seq).toBe(2);
    expect(view.transcript.map((entry) => entry.kind)).toEqual(["user"]);
  });

  it("does not mutate the view it is given", () => {
    const before = fold(log(opened("api", 12)));
    const frozen = structuredClone(before);
    const [, event] = log(
      { type: "user_message", text: "x" },
      updated("api", 12, { state: "merged" }),
    );
    applyEvent(before, event);
    expect(before).toEqual(frozen);
  });
});

describe("applyEvent: messages between agents", () => {
  const dispatch = makeMessage("m1", { kind: "dispatch", body: "Add /health" });
  const note = makeMessage("m2", {
    kind: "note",
    from_session_id: "s2",
    from_agent_id: "a2",
    to_session_id: "s1",
    to_agent_id: "a1",
  });

  it("shows a message sent from this session and one received in it, each on its side", () => {
    const view = fold(
      log({ type: "message_sent", message: dispatch }, [
        null,
        { type: "message_received", message: note },
      ]),
    );
    expect(view.transcript).toEqual([
      {
        kind: "message",
        key: "message:m1",
        ts: 1000,
        agentId: "a1",
        direction: "sent",
        message: dispatch,
      },
      {
        kind: "message",
        key: "message:m2",
        ts: 1001,
        agentId: "a1",
        direction: "received",
        message: note,
      },
    ]);
  });

  it("never shows the same message twice: a note to this session's user is sent and received here", () => {
    const toUser = makeMessage("m3", { to_session_id: "s1", to_agent_id: null, body: "Half way." });
    const view = fold(
      log(
        { type: "message_sent", message: toUser },
        [null, { type: "message_received", message: toUser }],
        { type: "message_sent", message: toUser },
      ),
    );
    expect(view.transcript).toHaveLength(1);
    expect(view.transcript[0]).toMatchObject({ kind: "message", direction: "sent", agentId: "a1" });
    expect(view.seq).toBe(3);
  });

  it("attributes a received message to the agent it is for, and none when it is for the user", () => {
    const fromUserElsewhere = makeMessage("m4", {
      from_agent_id: null,
      to_session_id: "s1",
      to_agent_id: null,
    });
    const view = fold(
      log(
        [null, { type: "message_received", message: note }],
        [null, { type: "message_received", message: fromUserElsewhere }],
      ),
    );
    expect(
      view.transcript.map((entry) => (entry.kind === "message" ? entry.agentId : "?")),
    ).toEqual(["a1", null]);
  });

  it("ignores an event that carries no message, and keeps its place in the sequence", () => {
    const view = fold(
      log({ type: "message_sent" } as unknown as EventBody, { type: "user_message", text: "x" }),
    );
    expect(kinds(view)).toEqual(["user"]);
    expect(view.seq).toBe(2);
  });
});

describe("applyEvent: questions", () => {
  const question = {
    id: "q1",
    text: "Header or footer?",
    options: ["Header", "Footer"],
    gate: false,
  };

  it("keeps an asked question open and shows it where it was asked", () => {
    const view = fold(
      log(
        { type: "user_message", text: "go" },
        { type: "question_asked", question },
        status("waiting"),
      ),
    );
    expect(view.openQuestions).toEqual([{ question, agentId: "a1", ts: 1001, seq: 2 }]);
    expect(view.transcript[1]).toEqual({
      kind: "question",
      key: "question:q1",
      ts: 1001,
      agentId: "a1",
      question,
      outcome: { state: "pending" },
    });
    // Waiting on the user is not the end of a turn: the question stays open.
    expect(view.status).toBe("waiting");
  });

  it("closes the question with the user's answer", () => {
    const view = fold(
      log(
        { type: "question_asked", question },
        { type: "question_answered", question_id: "q1", answer: "Header", by: "user" },
      ),
    );
    expect(view.openQuestions).toEqual([]);
    expect(view.transcript).toHaveLength(1);
    expect(view.transcript[0]).toMatchObject({
      kind: "question",
      outcome: { state: "answered", answer: "Header", by: "user" },
    });
  });

  it("shows a question the session ended before as no longer needed, not as answered", () => {
    const view = fold(
      log(
        { type: "question_asked", question },
        { type: "question_answered", question_id: "q1", answer: "", by: "expired" },
      ),
    );
    expect(view.openQuestions).toEqual([]);
    expect(view.transcript[0]).toMatchObject({ kind: "question", outcome: { state: "expired" } });
  });

  it("closes a question that is not the first row", () => {
    const view = fold(
      log(
        { type: "user_message", text: "go" },
        { type: "question_asked", question },
        { type: "question_answered", question_id: "q1", answer: "Footer", by: "user" },
      ),
    );
    expect(view.transcript[1]).toMatchObject({
      kind: "question",
      outcome: { state: "answered", answer: "Footer", by: "user" },
    });
  });

  it("keeps several questions open, oldest first, and closes the one that is answered", () => {
    const second = { id: "q2", text: "Which color?", options: [], gate: false };
    const view = fold(
      log(
        { type: "question_asked", question },
        { type: "question_asked", question: second },
        { type: "question_answered", question_id: "q1", answer: "Footer", by: "user" },
      ),
    );
    expect(view.openQuestions.map((one) => one.question.id)).toEqual(["q2"]);
    expect(kinds(view)).toEqual(["question", "question"]);
  });

  it("replaces a question asked again in place, and keeps it open as the newest", () => {
    const second = { id: "q2", text: "Which color?", options: [], gate: false };
    const again = { ...question, text: "Header or footer, finally?" };
    const view = fold(
      log(
        { type: "question_asked", question },
        { type: "question_asked", question: second },
        { type: "question_asked", question: again },
      ),
    );
    expect(view.transcript.map((entry) => entry.key)).toEqual(["question:q1", "question:q2"]);
    expect(view.transcript[0]).toMatchObject({ ts: 1002, question: again });
    expect(view.openQuestions.map((one) => [one.question.id, one.seq])).toEqual([
      ["q2", 2],
      ["q1", 3],
    ]);
  });

  it("ignores an answer to a question the log never asked", () => {
    const view = fold(
      log({ type: "question_answered", question_id: "nope", answer: "x", by: "user" }),
    );
    expect(view.transcript).toEqual([]);
    expect(view.openQuestions).toEqual([]);
  });
});

describe("applyEvent: subagents", () => {
  const task = (id: string, state: Item["status"] = "running"): Item => ({
    id,
    status: state,
    content: {
      kind: "tool",
      name: "Task",
      tool_kind: "task",
      title: `task ${id}`,
      input: {},
      output: null,
      locations: [],
    },
  });
  const sub = (id: string, role: string): Agent => makeSubagent(id, role);

  it("adds a subagent to the session and attributes what it emits to it", () => {
    const view = fold(
      log(
        { type: "agent_spawned", agent },
        { type: "item_started", item: task("t1") },
        ["a1", { type: "agent_spawned", agent: sub("sub1", "explorer") }],
        ["sub1", { type: "item_started", item: toolItem("t1a", null) }],
        ["sub1", { type: "error", message: "rate limited" }],
        ["sub1", { type: "usage", cost_usd: 0.01, tokens_in: 10, tokens_out: 2 }],
        ["sub1", { type: "agent_status", status: "done" }],
      ),
    );
    expect(view.agents.map((one) => [one.id, one.kind, one.status, one.cost_usd])).toEqual([
      ["a1", "process", "starting", 0],
      ["sub1", "subagent", "done", 0.01],
    ]);
    expect(view.transcript.map((entry) => ("agentId" in entry ? entry.agentId : null))).toEqual([
      "a1",
      "sub1",
      "sub1",
    ]);
  });

  it("links a subagent to its parent's newest delegation call still running", () => {
    const view = fold(
      log(
        { type: "agent_spawned", agent },
        { type: "item_started", item: task("t0") },
        { type: "item_completed", item: task("t0", "completed") },
        { type: "item_started", item: task("t1") },
        ["a1", { type: "agent_spawned", agent: sub("sub1", "explorer") }],
        { type: "item_started", item: task("t2") },
        ["a1", { type: "agent_spawned", agent: sub("sub2", "reviewer") }],
        // A third one with no call left to claim.
        ["a1", { type: "agent_spawned", agent: sub("sub3", "tester") }],
      ),
    );
    expect(view.subagentCalls).toEqual({ sub1: "t1", sub2: "t2" });
  });

  it("prefers the call the spawn names as its cause", () => {
    const events = log(
      { type: "agent_spawned", agent },
      { type: "item_started", item: task("t1") },
      { type: "item_started", item: task("t2") },
      ["a1", { type: "agent_spawned", agent: sub("sub1", "explorer") }],
    );
    // `t1` started with the event `e2`.
    events[3] = { ...events[3], parent_id: "e2" };
    expect(fold(events).subagentCalls).toEqual({ sub1: "t1" });
  });

  it("never links a subagent to a call that is no delegation", () => {
    const events = log(
      { type: "agent_spawned", agent },
      { type: "item_started", item: toolItem("b1", null) },
      ["a1", { type: "agent_spawned", agent: sub("sub1", "explorer") }],
      ["a1", { type: "agent_spawned", agent: sub("sub2", "reviewer") }],
    );
    // `sub2` names the Bash call's start as its cause.
    events[3] = { ...events[3], parent_id: "e2" };
    expect(fold(events).subagentCalls).toEqual({});
  });

  it("keeps the link when the subagent is announced again", () => {
    const view = fold(
      log(
        { type: "agent_spawned", agent },
        { type: "item_started", item: task("t1") },
        ["a1", { type: "agent_spawned", agent: sub("sub1", "explorer") }],
        { type: "item_started", item: task("t2") },
        ["a1", { type: "agent_spawned", agent: { ...sub("sub1", "explorer"), status: "done" } }],
      ),
    );
    expect(view.subagentCalls).toEqual({ sub1: "t1" });
    expect(view.agents.find((one) => one.id === "sub1")?.status).toBe("done");
  });
});

describe("applyEvent: workflow runs", () => {
  const begin: [null, EventBody] = [
    null,
    {
      type: "workflow_started",
      workflow_id: "implement-test-review",
      name: "Implement, test, review",
      graph: specGraph(),
      budget_usd: 5,
    },
  ];
  const on = (node_id: string): [null, EventBody] => [
    null,
    { type: "workflow_node", node_id, phase: "started", port: null, outcome: null },
  ];
  const off = (node_id: string, port: string, outcome: string | null = null): [null, EventBody] => [
    null,
    { type: "workflow_node", node_id, phase: "finished", port, outcome },
  ];
  const through = (node_id: string, port: string, outcome: string | null = null) => [
    on(node_id),
    off(node_id, port, outcome),
  ];
  const end = (status: "success" | "failed", reason: string | null = null): [null, EventBody] => [
    null,
    { type: "workflow_finished", status, reason },
  ];
  const edge = (from: string, port: string, to: string) => ({ from, port, to });

  /** The spec's example, failing its checks twice before it passes and ships. */
  const success = (): Event[] =>
    log(
      begin,
      ...through("start", "next"),
      ...through("implement", "done", "Added the badge"),
      ...through("tests", "fail", "cargo test: 1 failed"),
      ...through("retry", "repeat"),
      ...through("fix", "done"),
      ...through("tests", "fail", "cargo test: 1 failed"),
      ...through("retry", "repeat"),
      ...through("fix", "done"),
      ...through("tests", "pass"),
      ...through("review", "approve", "approve"),
      ...through("gate", "approve", "looks good"),
      ...through("ship", "done", "https://github.com/acme/web/pull/7"),
      ...through("ok", "done"),
      end("success"),
    );

  const nodeOf = (view: SessionView, id: string) =>
    view.workflow?.nodes.find((one) => one.id === id);

  it("folds a whole run: states, runs, last ports, outcomes, taken edges in order with repeats", () => {
    const view = fold(success());
    const run = view.workflow;
    expect(run).toMatchObject({
      workflow_id: "implement-test-review",
      name: "Implement, test, review",
      status: "success",
      reason: null,
      budget_usd: 5,
    });
    expect(nodeOf(view, "tests")).toEqual({
      id: "tests",
      state: "finished",
      runs: 3,
      last_port: "pass",
      outcome: null,
      iteration: null,
      max: null,
    });
    expect(nodeOf(view, "retry")).toMatchObject({ runs: 2, last_port: "repeat" });
    expect(nodeOf(view, "fix")).toMatchObject({ runs: 2, state: "finished" });
    expect(nodeOf(view, "gate")).toMatchObject({ last_port: "approve", outcome: "looks good" });
    expect(nodeOf(view, "gave-up")).toMatchObject({ state: "idle", runs: 0, last_port: null });
    expect(run?.taken).toEqual([
      edge("start", "next", "implement"),
      edge("implement", "done", "tests"),
      edge("tests", "fail", "retry"),
      edge("retry", "repeat", "fix"),
      edge("fix", "done", "tests"),
      edge("tests", "fail", "retry"),
      edge("retry", "repeat", "fix"),
      edge("fix", "done", "tests"),
      edge("tests", "pass", "review"),
      edge("review", "approve", "gate"),
      edge("gate", "approve", "ship"),
      edge("ship", "done", "ok"),
    ]);
  });

  it("marks the node running between its start and its end, one at a time", () => {
    const view = fold(log(begin, ...through("start", "next"), on("implement")));
    expect(nodeOf(view, "implement")).toMatchObject({ state: "active", runs: 1 });
    expect(view.workflow?.nodes.filter((one) => one.state === "active")).toHaveLength(1);
    expect(view.workflow?.status).toBe("running");
  });

  it("folds a failed run: the loop runs out and the run ends with its reason", () => {
    const tries = [1, 2, 3].flatMap(() => [
      ...through("tests", "fail", "cargo test: 1 failed"),
      ...through("retry", "repeat"),
      ...through("fix", "done"),
    ]);
    const view = fold(
      log(
        begin,
        ...through("start", "next"),
        ...through("implement", "done"),
        ...tries,
        ...through("tests", "fail"),
        ...through("retry", "exhausted"),
        on("gave-up"),
        end("failed", "retry left through exhausted"),
      ),
    );
    expect(view.workflow).toMatchObject({
      status: "failed",
      reason: "retry left through exhausted",
    });
    expect(nodeOf(view, "retry")).toMatchObject({ runs: 4, last_port: "exhausted" });
    expect(nodeOf(view, "tests")).toMatchObject({ runs: 4 });
    // Nothing stays running once the run is over.
    expect(view.workflow?.nodes.some((one) => one.state === "active")).toBe(false);
    expect(view.workflow?.taken.at(-1)).toEqual(edge("retry", "exhausted", "gave-up"));
  });

  it("is idempotent: a replayed event changes nothing", () => {
    const events = success();
    const once = fold(events);
    expect(applyEvents(once, events).view).toBe(once);
    for (const event of events) {
      expect(applyEvent(once, event)).toEqual({ view: once, outcome: "duplicate" });
    }
    // The same log folded again gives the same run.
    expect(fold(events)).toEqual(once);
  });

  it("ignores what it does not understand without throwing", () => {
    const before = fold(log(begin, ...through("start", "next")));
    const odd = log(
      begin,
      ...through("start", "next"),
      on("nowhere"),
      [
        null,
        {
          type: "workflow_node",
          node_id: "implement",
          phase: "paused",
          port: null,
          outcome: null,
        } as unknown as EventBody,
      ],
      [null, { type: "workflow_teleported", node_id: "implement" } as unknown as EventBody],
    );
    const view = fold(odd);
    expect(view.workflow).toEqual(before.workflow);
    expect(view.transcript).toEqual(before.transcript);
    expect(view.seq).toBe(odd.length);
  });

  it("finishes a node that names no port without a row, keeping its last port", () => {
    const view = fold(
      log(begin, ...through("implement", "done"), on("implement"), [
        null,
        {
          type: "workflow_node",
          node_id: "implement",
          phase: "finished",
          port: null,
          outcome: "stopped",
        },
      ]),
    );
    expect(nodeOf(view, "implement")).toMatchObject({
      state: "finished",
      last_port: "done",
      outcome: "stopped",
      runs: 2,
    });
    const notes = view.transcript.flatMap((entry) =>
      entry.kind === "workflow" ? [entry.note.what] : [],
    );
    expect(notes).toEqual(["started", "node_started", "node_started"]);
  });

  it("ignores nodes and ends that come before the run's start", () => {
    const view = fold(log(on("implement"), off("implement", "done"), end("success")));
    expect(view.workflow).toBeNull();
    expect(view.transcript).toEqual([]);
  });

  it("keeps the reason of the end as the server gave it", () => {
    const view = fold(log(begin, end("failed", "")));
    expect(view.workflow?.reason).toBe("");
  });

  it("writes light rows: the start, each step that starts, the results that are news, the end", () => {
    const view = fold(success());
    const notes = view.transcript.flatMap((entry) =>
      entry.kind === "workflow" ? [entry.note] : [],
    );
    expect(view.transcript.every((entry) => entry.kind === "workflow")).toBe(true);
    expect(notes.at(0)).toEqual({ what: "started", name: "Implement, test, review" });
    expect(notes.at(-1)).toEqual({ what: "finished", status: "success", reason: null });
    // Never a row for start or end.
    expect(
      notes.some((note) => "nodeId" in note && (note.nodeId === "start" || note.nodeId === "ok")),
    ).toBe(false);
    const startedRows = notes.flatMap((note) =>
      note.what === "node_started" ? [`${note.nodeId}#${note.run}`] : [],
    );
    expect(startedRows).toEqual([
      "implement#1",
      "tests#1",
      "retry#1",
      "fix#1",
      "tests#2",
      "retry#2",
      "fix#2",
      "tests#3",
      "review#1",
      "gate#1",
      "ship#1",
    ]);
    const finishedRows = notes.flatMap((note) =>
      note.what === "node_finished" ? [`${note.nodeId}.${note.port}:${note.failure}`] : [],
    );
    // A check that passes, an agent that is done and a loop that repeats are not news.
    expect(finishedRows).toEqual([
      "tests.fail:true",
      "tests.fail:true",
      "review.approve:false",
      "gate.approve:false",
    ]);
  });

  it("has rows for a rejected gate, a loop that runs out, nothing to commit and a failed run", () => {
    const graph = specGraph();
    graph.nodes.push({
      id: "save",
      kind: "commit",
      label: "wip",
      ports: [
        { name: "done", failure: false },
        { name: "nothing", failure: false },
        { name: "failed", failure: true },
      ],
    });
    const view = fold(
      log(
        [null, { type: "workflow_started", workflow_id: "w", name: "W", graph, budget_usd: null }],
        ...through("save", "nothing"),
        ...through("save", "done"),
        ...through("gate", "reject", "not yet"),
        ...through("retry", "exhausted"),
        end("failed", "gate left through reject"),
      ),
    );
    const finished = view.transcript.flatMap((entry) =>
      entry.kind === "workflow" && entry.note.what === "node_finished"
        ? [[entry.note.nodeId, entry.note.port, entry.note.outcome, entry.note.failure]]
        : [],
    );
    expect(finished).toEqual([
      ["save", "nothing", null, false],
      ["gate", "reject", "not yet", true],
      ["retry", "exhausted", null, true],
    ]);
    expect(view.transcript.at(-1)).toMatchObject({
      kind: "workflow",
      agentId: null,
      note: { what: "finished", status: "failed", reason: "gate left through reject" },
    });
  });
});

describe("worktree clean-up", () => {
  it("marks a repo whose worktree was deleted until it is recreated", () => {
    const event = (seq: number, body: EventBody): Event => ({
      id: `e${seq}`,
      session_id: "s1",
      seq,
      ts: seq,
      agent_id: null,
      parent_id: null,
      body,
    });
    const removed = applyEvents(emptySessionView, [
      event(1, { type: "worktree_removed", session_repo_id: "r1" }),
      event(2, { type: "worktree_removed", session_repo_id: "r2" }),
    ]).view;
    expect(removed.removedWorktrees).toEqual(["r1", "r2"]);
    const back = applyEvents(removed, [
      event(3, { type: "worktree_restored", session_repo_id: "r1" }),
    ]).view;
    expect(back.removedWorktrees).toEqual(["r2"]);
    const deleted = applyEvents(back, [
      event(4, {
        type: "branch_deleted",
        session_repo_id: "r2",
        branch: "calin/x-abc123",
        tip: "a".repeat(40),
        local: true,
        remote: false,
      }),
    ]).view;
    expect(deleted.deletedBranches).toEqual(["r2"]);
    const freed = applyEvents(deleted, [
      event(5, {
        type: "build_folders_freed",
        worktree_session_id: "s2",
        session_repo_id: "r1",
        repo_name: "api",
        folders: ["node_modules", "target"],
        bytes: 2048,
      }),
    ]).view;
    expect(freed.transcript.at(-1)).toEqual({
      kind: "freed",
      key: "event:e5",
      ts: 5,
      agentId: null,
      repoName: "api",
      folders: ["node_modules", "target"],
      bytes: 2048,
      clean: null,
    });
  });
});

describe("repo commands an agent proposed", () => {
  it("adds a row with the repo, the keys and the reason", () => {
    const view = applyEvents(emptySessionView, [
      {
        id: "e1",
        session_id: "s1",
        seq: 1,
        ts: 7,
        agent_id: "a1",
        parent_id: null,
        body: {
          type: "repo_commands_proposed",
          repo_name: "web",
          keys: ["setup", "clean"],
          reason: "the Makefile changed",
        },
      },
    ]).view;
    expect(view.transcript.at(-1)).toEqual({
      kind: "proposed",
      key: "event:e1",
      ts: 7,
      agentId: "a1",
      repoName: "web",
      keys: ["setup", "clean"],
      reason: "the Makefile changed",
    });
  });
});

describe("input that waits for the agent", () => {
  const user = (view: SessionView) => view.transcript.filter((row) => row.kind === "user");

  it("marks a message queued with what it waits for, until the agent has it", () => {
    const queued = fold(
      log(
        [null, { type: "user_message", text: "also this" }],
        [null, { type: "input_queued", input_id: "e1", until: "next_step" }],
      ),
    );
    expect(user(queued)).toMatchObject([{ text: "also this", queued: "next_step" }]);
    // Waiting for something else now: the newest reason is the one shown.
    const later = fold(
      [
        {
          ...log([null, { type: "input_queued", input_id: "e1", until: "slot" }])[0],
          id: "e3",
          seq: 3,
        },
      ],
      queued,
    );
    expect(user(later)[0]).toMatchObject({ queued: "slot" });
    const handed = fold(
      [{ ...log({ type: "input_handed", input_id: "e1" })[0], id: "e4", seq: 4 }],
      later,
    );
    expect(user(handed)[0]).not.toHaveProperty("queued");
  });

  it("says when the agent was written a message it reads at its next step", () => {
    const held = fold(
      log(
        [null, { type: "user_message", text: "also this" }],
        [null, { type: "input_queued", input_id: "e1", until: "next_step" }],
      ),
    );
    expect(user(held)[0]).not.toHaveProperty("written");
    const written = fold(
      [
        {
          ...log([
            null,
            { type: "input_queued", input_id: "e1", until: "next_step", written: true },
          ])[0],
          id: "e3",
          seq: 3,
        },
      ],
      held,
    );
    expect(user(written)[0]).toMatchObject({ queued: "next_step", written: true });
  });

  it("drops a message the user took back, and only that one", () => {
    const view = fold(
      log(
        [null, { type: "user_message", text: "keep" }],
        [null, { type: "user_message", text: "take back" }],
        [null, { type: "input_queued", input_id: "e2", until: "turn_end" }],
        [null, { type: "input_withdrawn", input_id: "e2" }],
      ),
    );
    expect(user(view).map((row) => (row.kind === "user" ? row.text : ""))).toEqual(["keep"]);
  });

  it("shows a message of an old log, which has neither event, as delivered", () => {
    const view = fold(log([null, { type: "user_message", text: "hi" }]));
    expect(user(view)[0]).not.toHaveProperty("queued");
  });

  it("leaves the rows alone for an input that is not the user's", () => {
    const view = fold(
      log(
        [null, { type: "user_message", text: "hi" }],
        [null, { type: "input_queued", input_id: "e9", until: "turn_end" }],
      ),
    );
    expect(user(view)[0]).not.toHaveProperty("queued");
  });
});

describe("links an agent creates", () => {
  it("shows a pull request and an issue the moment their work_linked events arrive", () => {
    const link = (kind: "issue" | "pull_request", number: number): EventBody => ({
      type: "work_linked",
      link: {
        session_id: SESSION,
        repo_id: "api",
        kind,
        number,
        url: `https://github.com/acme/api/${kind === "issue" ? "issues" : "pull"}/${number}`,
        title: `#${number}`,
        origin: "opened",
        branch: null,
        linked_at: 1000,
      },
    });
    const view = fold(log(link("pull_request", 12), link("issue", 7), link("issue", 7)));
    expect(view.links.map((one) => [one.kind, one.number, one.origin])).toEqual([
      ["pull_request", 12, "opened"],
      ["issue", 7, "opened"],
    ]);
  });
});
