import { sessionTopic } from "@calin/client/api/socket";
import { contextOf, type ContextUsage } from "@calin/client/sessionView";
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
import { sessionVersion } from "../../app/sessionDetail";
import {
  flowModel,
  foldUserTraffic,
  NO_TRAFFIC,
  type FlowModel,
  type StatusEvent,
  type UserTraffic,
} from "./team";

/** How long a burst of events waits before the graph is read again: one read per burst. */
export const RELOAD_DELAY_MS = 400;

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
export function useTeam(task: Accessor<string>): TeamData {
  const { api, socket, sessions } = useContext(AppDataContext);
  const [graph, setGraph] = createSignal<Graph | undefined>();
  const [team, setTeam] = createSignal<readonly TeamMember[]>([]);
  const [traffic, setTraffic] = createSignal<Readonly<Record<string, UserTraffic>>>({});
  const [statuses, setStatuses] = createSignal<Readonly<Record<string, StatusEvent>>>({});
  const [contexts, setContexts] = createSignal<Readonly<Record<string, ContextUsage>>>({});
  const [problem, setProblem] = createSignal<string | undefined>();
  const [ask, setAsk] = createSignal(0);

  // Every session of the tree, as the task list last announced them.
  const treeVersion = createMemo(() =>
    sessions
      .list()
      .filter((session) => session.root_session_id === task())
      .map(sessionVersion)
      .join("|"),
  );

  createEffect(
    () => [task(), treeVersion(), ask()] as const,
    ([id]) => {
      let current = true;
      Promise.all([api.getGraph(id), api.getTeam(id)]).then(
        ([read, members]) => {
          if (!current) return;
          setGraph(read);
          setTeam(members);
          setProblem(undefined);
        },
        (error: unknown) => {
          if (current) setProblem(messageOf(error));
        },
      );
      return () => {
        current = false;
      };
    },
  );

  // One subscription per session of the team: its events count the user's links and say when
  // to read the graph again. A session that stays in the team keeps its subscription; only a new
  // one replays its log.
  let timer: ReturnType<typeof setTimeout> | undefined;
  const reload = () => {
    clearTimeout(timer);
    timer = setTimeout(() => setAsk((n) => n + 1), RELOAD_DELAY_MS);
  };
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
      .join(" "),
  );
  createEffect(members, (joined) => {
    const ids = new Set(joined === "" ? [] : joined.split(" "));
    for (const [id, stop] of followed)
      if (!ids.has(id)) {
        stop();
        followed.delete(id);
      }
    for (const id of ids) if (!followed.has(id)) followed.set(id, follow(id));
  });
  // A new task starts from nothing: its sessions are other sessions. Through a memo: an effect
  // does not compare, and the task's accessor also moves when another part of the address does,
  // which would drop the counts of sessions that are still followed and never replay.
  createEffect(createMemo(task), () => {
    setTraffic({});
    setStatuses({});
    setContexts({});
    // The other task's team says nothing of this one: until this one is read, nothing is known.
    setGraph(undefined);
    setTeam([]);
  });
  onSettled(() => () => {
    clearTimeout(timer);
    for (const stop of followed.values()) stop();
    followed.clear();
  });

  const model = createMemo(() => {
    const read = graph();
    const counts = traffic();
    return read === undefined
      ? { agents: [], links: [] }
      : flowModel(read, team(), (id) => counts[id] ?? NO_TRAFFIC, statuses());
  });
  return { graph, model, team, contexts, loaded: () => graph() !== undefined, problem };
}
