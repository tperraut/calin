// What goes on behind an agent's chat: the work below it that runs, waits for the user or failed.
// Pure: the strip above the message box draws it.
import type { Session } from "@calin/client/gen/Session";
import type { SessionDetail } from "@calin/client/gen/SessionDetail";
import { counted } from "@calin/client/words";
import { canStop } from "../../model/task";
import type { TaskState } from "../../ui/states";
import { currentStep } from "../details/info";
import type { FlowAgent, Subagent } from "./team";

export type StripRow = {
  id: string;
  /** How many listed agents it hangs under. */
  depth: number;
} & (
  | { kind: "agent"; agent: FlowAgent; queued: boolean }
  | { kind: "subagent" | "command"; subagent: Subagent; failed: boolean }
);

/** The role a background shell command has among the subagents. */
const COMMAND_ROLE = "shell";

/** Whether the agent has ended a turn since `failedAt`, so that the failure is dealt with. */
function movedOn(agent: FlowAgent, failedAt: number): boolean {
  if (agent.state === "done") return true;
  if (agent.endedTurnAt !== undefined) return agent.endedTurnAt >= failedAt;
  // An old server does not date the turns: at rest, the last output is close to the last end.
  const { turn_started_at: started = null, last_output_at: output = null } = agent.activity ?? {};
  return started === null && output !== null && output > failedAt;
}

/** The rows of the chat of the agent that leads `leadSessionId`: everything below it, as a tree. */
export function stripRows(from: {
  leadSessionId: string;
  agents: readonly FlowAgent[];
  sessions: readonly Session[];
}): StripRow[] {
  const sessions = new Map(from.sessions.map((session) => [session.id, session]));
  const agents = new Map(from.agents.map((agent) => [agent.sessionId, agent]));
  const root = from.agents.find((agent) => agent.centre)?.sessionId;
  const parentOf = (agent: FlowAgent) =>
    agent.centre ? undefined : (sessions.get(agent.sessionId)?.parent_session_id ?? root);
  const childrenOf = (sessionId: string) =>
    from.agents.filter((agent) => parentOf(agent) === sessionId);

  const failed = (agent: FlowAgent) =>
    agent.state === "error" && sessions.get(agent.sessionId)?.status !== "waiting";
  const dealtWith = (agent: FlowAgent): boolean => {
    const parent = agents.get(parentOf(agent) ?? "");
    if (parent === undefined) return false;
    return (
      movedOn(parent, agent.failedAt ?? sessions.get(agent.sessionId)?.updated_at ?? 0) ||
      (failed(parent) && dealtWith(parent))
    );
  };
  const listed = (agent: FlowAgent) =>
    agent.state !== "review" && agent.state !== "done" && !(failed(agent) && dealtWith(agent));

  const subagentRows = (agent: FlowAgent, depth: number): StripRow[] => {
    const row = (subagent: Subagent, hasFailed: boolean): StripRow => ({
      kind: subagent.role === COMMAND_ROLE ? "command" : "subagent",
      id: subagent.id,
      depth,
      subagent,
      failed: hasFailed,
    });
    const failures =
      agent.state === "error"
        ? []
        : agent.failedSubagents.filter(
            (one) =>
              !movedOn(agent, one.failedAt) && (one.starterEndedTurnAt ?? -Infinity) < one.failedAt,
          );
    return [
      ...agent.runningSubagents.map((one) => row(one, false)),
      ...failures.map((one) => row(one, true)),
    ];
  };
  const below = (sessionId: string, depth: number): StripRow[] => {
    const agent = agents.get(sessionId);
    const own = agent === undefined ? [] : subagentRows(agent, depth);
    return [
      ...own.filter((row) => row.kind === "subagent"),
      ...childrenOf(sessionId).flatMap((child): StripRow[] => {
        if (!listed(child)) return below(child.sessionId, depth);
        const queued = sessions.get(child.sessionId)?.status === "queued";
        return [
          { kind: "agent", id: child.id, depth, agent: child, queued },
          ...below(child.sessionId, depth + 1),
        ];
      }),
      ...own.filter((row) => row.kind === "command"),
    ];
  };
  return below(from.leadSessionId, 0);
}

const ASKING: ReadonlySet<TaskState> = new Set(["question", "permission", "silent"]);
export const needsUser = (row: StripRow): boolean =>
  row.kind === "agent" && ASKING.has(row.agent.state);
export const hasError = (row: StripRow): boolean =>
  row.kind === "agent" ? row.agent.state === "error" : row.failed;

export type StripSummary = {
  needsYou: string | undefined;
  errors: string | undefined;
  work: string[];
};

/**
 * The counts of the collapsed line. What runs inside a listed agent is that agent's work, so only
 * the chat's own subagents and commands count; an error counts wherever it is.
 */
export function stripSummary(rows: readonly StripRow[]): StripSummary {
  const waiting = rows.filter(needsUser).length;
  const errors = rows.filter(hasError).length;
  const active = rows.filter((row) => !hasError(row) && (row.kind === "agent" || row.depth === 0));
  const commands = active.filter((row) => row.kind === "command").length;
  const agents = active.length - commands;
  const work = [
    ...(agents > 0 ? [counted(agents, "agent", "agents")] : []),
    ...(commands > 0 ? [counted(commands, "command", "commands")] : []),
  ];
  return {
    needsYou: waiting > 0 ? counted(waiting, "needs you", "need you") : undefined,
    errors: errors > 0 ? counted(errors, "error", "errors") : undefined,
    work: work.map((part, at) => (at === work.length - 1 ? `${part} in background` : part)),
  };
}

export type StepUnderWay = { place: string; title: string; needsYou: boolean };

/** The step of a task that goes on; one that is over or archived may have left a step running. */
export function stepUnderWay(
  task: Pick<SessionDetail, "session" | "steps">,
): StepUnderWay | undefined {
  const { session, steps = [] } = task;
  if (session.archived === true || !canStop(session.status)) return undefined;
  const at = currentStep(steps);
  const step = steps[at];
  if (step === undefined) return undefined;
  return {
    place: `Step ${at + 1} of ${steps.length}`,
    title: step.title,
    needsYou: step.state === "needs_user",
  };
}
