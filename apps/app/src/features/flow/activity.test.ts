import type { AgentActivity } from "@calin/client/gen/AgentActivity";
import { describe, expect, it } from "vite-plus/test";
import { activityLine, elapsedLabel, SILENT_AFTER_MS } from "./activity";

const NOW = 1_800_000_000_000;
const MIN = 60_000;

const activity = (patch: Partial<AgentActivity> = {}): AgentActivity => ({
  running: null,
  open_tools: 0,
  last_output_at: null,
  turn_started_at: null,
  waiting_for: [],
  ...patch,
});
const tool = (minutesAgo: number, title = "cargo test") => ({
  kind: "execute" as const,
  title,
  started_at: NOW - minutesAgo * MIN,
});

describe("the line that says what an agent does", () => {
  it("names the oldest open tool and how long it runs, with how many others are open", () => {
    const one = activity({ running: tool(4), open_tools: 1, last_output_at: NOW - 5_000 });
    expect(activityLine(one, "working", NOW)).toMatchObject({
      text: "Running cargo test · 4 min",
      silent: false,
    });
    const three = activity({ running: tool(4), open_tools: 3, last_output_at: NOW - 5_000 });
    expect(activityLine(three, "working", NOW)?.text).toBe("Running cargo test · 4 min +2");
  });

  it("says thinking, since the last output, when a turn runs with no tool open", () => {
    const thinking = activity({ turn_started_at: NOW - 3 * MIN, last_output_at: NOW - 40_000 });
    expect(activityLine(thinking, "working", NOW)?.text).toBe("Thinking · 40 s");
    // No output yet: since the turn began.
    expect(activityLine(activity({ turn_started_at: NOW - 12_000 }), "working", NOW)?.text).toBe(
      "Thinking · 12 s",
    );
  });

  it("warns once a tool is open and nothing came out for more than the threshold", () => {
    const since = NOW - SILENT_AFTER_MS - MIN;
    const line = activityLine(
      activity({ running: tool(30), open_tools: 1, last_output_at: since }),
      "working",
      NOW,
    );
    expect(line).toMatchObject({ text: "Silent for 6 min", silent: true });
    expect(line?.hint).toMatch(/^No output since .*\d\d:\d\d/);
    expect(line?.hint).toContain("You can interrupt the turn from its conversation.");
    // Exactly at the threshold it is not yet silent.
    const edge = activity({
      running: tool(30),
      open_tools: 1,
      last_output_at: NOW - SILENT_AFTER_MS,
    });
    expect(activityLine(edge, "working", NOW)?.silent).toBe(false);
    // Without a tool open it only thinks: there is nothing a command could wait on.
    const idle = activity({ turn_started_at: since, last_output_at: since });
    expect(activityLine(idle, "working", NOW)?.silent).toBe(false);
  });

  it("warns of an agent the server calls silent, since its last output in the turn", () => {
    const quiet = activity({ turn_started_at: NOW - 16 * MIN, last_output_at: NOW - 60 * MIN });
    const line = activityLine(quiet, "silent", NOW);
    expect(line).toMatchObject({ text: "Silent for 16 min", silent: true });
    expect(line?.hint).toContain("The agent runs no command: it may be stuck.");
  });

  it("names the sessions an agent waits for", () => {
    const waiting = activity({
      waiting_for: [
        { session_id: "s2", role: "coder", title: "Write the API" },
        { session_id: "s3", role: null, title: "Test it" },
      ],
    });
    expect(activityLine(waiting, "waiting", NOW)?.text).toBe("Waiting for coder, Test it");
  });

  it("says nothing for an agent that needs the user, is done, or has no activity", () => {
    const busy = activity({ running: tool(1), open_tools: 1, last_output_at: NOW });
    expect(activityLine(busy, "question", NOW)).toBeUndefined();
    expect(activityLine(busy, "done", NOW)).toBeUndefined();
    expect(activityLine(undefined, "working", NOW)).toBeUndefined();
    expect(activityLine(activity(), "working", NOW)).toBeUndefined();
  });
});

describe("the elapsed time of a running tool", () => {
  it("counts from its start and turns to a warning past the threshold", () => {
    expect(elapsedLabel(NOW - 130_000, NOW)).toEqual({ text: "2 min 10 s", silent: false });
    expect(elapsedLabel(NOW - SILENT_AFTER_MS - 1_000, NOW).silent).toBe(true);
    expect(elapsedLabel(NOW + 5_000, NOW).text).toBe("0 s");
  });
});
