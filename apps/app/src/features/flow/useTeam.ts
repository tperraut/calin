import { sessionTopic } from "@calin/client/api/socket";
import {
  contextOf,
  foldUserTraffic,
  NO_TRAFFIC,
  type ContextUsage,
  type UserTraffic,
} from "@calin/client/sessionView";
import type { Graph } from "@calin/client/gen/Graph";
import type { TeamMember } from "@calin/client/gen/TeamMember";
import {
  createEffect,
  createMemo,
  createSignal,
  onSettled,
  useContext,
  type Accessor,
} from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { taskTreeVersion } from "../../app/sessionDetail";
import { flowModel, type FlowModel, type StatusEvent } from "./team";
import { useSessionView } from "./useSessionView";

/** How long a burst of events waits before the graph is read again: one read per burst. */
export const RELOAD_DELAY_MS = 400;

function refreshTeam(read: () => Promise<void>) {
  let state: "reading" | "queued" | "idle" | "stopped" = "idle";
  let timer: ReturnType<typeof setTimeout> | undefined;
  const finished = () => {
    if (state === "stopped") return;
    const queued = state === "queued";
    state = "idle";
    if (queued) request();
  };
  const start = () => {
    timer = undefined;
    state = "reading";
    void read().finally(finished);
  };
  const request = () => {
    if (state === "reading") state = "queued";
    if (state === "idle" && timer === undefined) timer = setTimeout(start, RELOAD_DELAY_MS);
  };
  start();
  return {
    request,
    stop() {
      state = "stopped";
      clearTimeout(timer);
    },
  };
}

export type TeamData = {
  graph: Accessor<Graph | undefined>;
  model: Accessor<FlowModel>;
  team: Accessor<readonly TeamMember[]>;
  /** The newest context report of each lead agent, by agent id. */
  contexts: Accessor<Readonly<Record<string, ContextUsage>>>;
  /** Read at least once. */
  loaded: Accessor<boolean>;
  /** Why the graph or the team could not be read, until they can. */
  problem: Accessor<string | undefined>;
};

/**
 * A task's team, live: the graph and the team (`GET /sessions/{id}/graph` and `/team`), read
 * again when a session of the tree moves or one of its agents does something, and what the
 * user and the agents said to each other, counted from each session's events.
 */
export function useTeam(
  task: Accessor<string>,
  showTeam: Accessor<boolean> = () => true,
): TeamData {
  const { api, socket, sessions } = useContext(AppDataContext);
  const [graph, setGraph] = createSignal<Graph | undefined>();
  const [team, setTeam] = createSignal<readonly TeamMember[]>([]);
  const [traffic, setTraffic] = createSignal<Readonly<Record<string, UserTraffic>>>({});
  const [statuses, setStatuses] = createSignal<Readonly<Record<string, StatusEvent>>>({});
  const [childContexts, setContexts] = createSignal<Readonly<Record<string, ContextUsage>>>({});
  const [problem, setProblem] = createSignal<string | undefined>();
  const currentTask = createMemo(task);
  const planner = useSessionView(() => (showTeam() ? currentTask() : undefined));
  const plannerTraffic = createMemo(() => planner.view().traffic);
  const plannerContexts = createMemo(() => planner.view().contextByAgent);
  const contexts = createMemo(() => ({ ...childContexts(), ...plannerContexts() }));
  const plannerStatus = createMemo(() => planner.view().status);
  const plannerReason = createMemo(() => planner.view().statusReason);
  let reload: () => void;

  const treeVersion = createMemo(() => taskTreeVersion(sessions.list(), currentTask()));

  createEffect(currentTask, (id) => {
    setTraffic({});
    setStatuses({});
    setContexts({});
    setGraph(undefined);
    setTeam([]);
    let current = true;
    const refresh = refreshTeam(async () => {
      try {
        const [next, members] = await Promise.all([api.getGraph(id), api.getTeam(id)]);
        if (!current) return;
        setGraph(next);
        setTeam(members);
        setProblem(undefined);
      } catch (error) {
        if (current) setProblem(messageOf(error));
      }
    });
    reload = refresh.request;
    return () => {
      current = false;
      refresh.stop();
    };
  });

  createEffect(
    () => [currentTask(), treeVersion()] as const,
    ([id], before) => {
      if (before?.[0] === id) reload();
    },
  );

  const follow = (id: string) => {
    let seen = 0;
    let head = Infinity;
    let counted = NO_TRAFFIC;
    return socket.subscribe(
      sessionTopic(id),
      (msg) => {
        if (msg.op === "subscribed") head = msg.head_seq;
        if (msg.op !== "event" || msg.event.seq <= seen) return;
        seen = msg.event.seq;
        const { body, agent_id: agent } = msg.event;
        if (body.type === "session_status") {
          setStatuses((all) => ({ ...all, [id]: body }));
        }
        if (body.type === "context_usage" && agent !== null) {
          setContexts((all) => ({ ...all, [agent]: contextOf(body) }));
        }
        const next = foldUserTraffic(counted, msg.event.body);
        if (next !== counted) {
          counted = next;
          setTraffic((all) => ({ ...all, [id]: next }));
        }
        // What the replay brings is already in the graph just read.
        if (msg.event.seq > head) reload();
      },
      () => (seen === 0 ? undefined : seen),
    );
  };
  const followed = new Map<string, () => void>();
  const members = createMemo(() =>
    team()
      .map((member) => member.session_id)
      .filter((id) => id !== currentTask())
      .join(" "),
  );
  createEffect(
    () => [members(), showTeam()] as const,
    ([joined, visible]) => {
      const ids = new Set(joined === "" ? [] : joined.split(" "));
      for (const [id, stop] of followed)
        if (!ids.has(id)) {
          stop();
          followed.delete(id);
        }
      if (!visible) return;
      const pending = [...ids].filter((id) => !followed.has(id));
      let frame: number | undefined;
      const next = () => {
        const id = pending.shift();
        if (id === undefined) return;
        followed.set(id, follow(id));
        if (pending.length) frame = requestAnimationFrame(next);
      };
      next();
      return () => {
        if (frame !== undefined) cancelAnimationFrame(frame);
      };
    },
  );
  onSettled(() => () => {
    for (const stop of followed.values()) stop();
    followed.clear();
  });

  const model = createMemo(() => {
    const read = graph();
    if (read === undefined) return { agents: [], links: [] };
    const counts = traffic();
    const root = currentTask();
    const status = plannerStatus();
    const allStatuses = { ...statuses() };
    if (status !== null)
      allStatuses[root] = { type: "session_status", status, reason: plannerReason() };
    return flowModel(
      read,
      team(),
      (id) => (id === root ? plannerTraffic() : (counts[id] ?? NO_TRAFFIC)),
      allStatuses,
    );
  });
  return { graph, model, team, contexts, loaded: () => graph() !== undefined, problem };
}
