// What an agent does now, as one short line: the oldest open tool, thinking, or who it waits
// for. Pure: the server sends the facts (`AgentActivity`), the clock comes from the caller.
import type { AgentActivity } from "@calin/client/gen/AgentActivity";
import { formatDuration } from "@calin/client/words";
import type { TaskState } from "../../ui/states";
import { resumeTime } from "./AutoResume";

/** A tool open and nothing out for longer than this is worth a warning. */
export const SILENT_AFTER_MS = 5 * 60_000;

/** How often a duration on screen moves. */
export const ACTIVITY_TICK_MS = 5_000;

export type ActivityLine = {
  text: string;
  /** Warn: the agent may be stuck. */
  silent: boolean;
  /** For the hover text of a silent agent. */
  hint: string | undefined;
};

/** How long something has run since `since`, and whether that is past the warning threshold. */
export function elapsedLabel(since: number, now: number): { text: string; silent: boolean } {
  return { text: formatDuration(now - since), silent: now - since > SILENT_AFTER_MS };
}

/** The line under an agent's state, or none when there is nothing to add to the state. */
export function activityLine(
  activity: AgentActivity | undefined,
  state: TaskState,
  now: number,
): ActivityLine | undefined {
  if (activity === undefined) return undefined;
  if (state === "waiting" && activity.waiting_for.length > 0) {
    const names = activity.waiting_for.map((child) => child.role ?? child.title);
    return { text: `Waiting for ${names.join(", ")}`, silent: false, hint: undefined };
  }
  if (state !== "working" && state !== "silent") return undefined;
  const { running, last_output_at: output, turn_started_at: turn } = activity;
  const quietSince = (since: number, why: string): ActivityLine => ({
    text: `Silent for ${formatDuration(now - since)}`,
    silent: true,
    hint: `No output since ${resumeTime(since, now)}. ${why} You can interrupt the turn from its conversation.`,
  });
  if (running !== null) {
    if (output !== null && now - output > SILENT_AFTER_MS) {
      return quietSince(output, "The agent may be waiting on a long command.");
    }
    const more = activity.open_tools > 1 ? ` +${activity.open_tools - 1}` : "";
    const text = `Running ${running.title} · ${formatDuration(now - running.started_at)}${more}`;
    return { text, silent: false, hint: undefined };
  }
  const since = output ?? turn;
  if (turn === null || since === null) return undefined;
  if (state === "silent") {
    return quietSince(Math.max(since, turn), "The agent runs no command: it may be stuck.");
  }
  return { text: `Thinking · ${formatDuration(now - since)}`, silent: false, hint: undefined };
}
