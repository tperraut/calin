import { sessionTopic, type SocketClient } from "@calin/client/api/socket";
import { applyEvent, emptySessionView, type SessionView } from "@calin/client/sessionView";
import {
  createEffect,
  createMemo,
  createSignal,
  untrack,
  useContext,
  type Accessor,
} from "solid-js";
import { AppDataContext, type AppData } from "../../app/data";

const RECENT_LIMIT = 4;
type Replay = { folded: SessionView; head: number; subscribed: boolean };
type LiveView = ReturnType<typeof follow>;
type Views = { live: Map<string, LiveView>; recent: Map<string, Replay> };
const bySocket = new WeakMap<SocketClient, Views>();

function follow(socket: SocketClient, id: string, replay: Replay, knownHead: Accessor<number>) {
  const topic = sessionTopic(id);
  const advanceHead = (seq = 0) => {
    replay.head = Math.max(replay.head, knownHead(), seq);
  };
  advanceHead();
  if (socket.state() === "reconnecting") replay.subscribed = false;
  const ready = () => replay.subscribed && replay.folded.seq >= replay.head;
  const [published, publish] = createSignal(ready() ? replay.folded : undefined);
  const stop = socket.subscribe(
    topic,
    (msg) => {
      if (msg.op === "subscribed") {
        advanceHead(msg.head_seq);
        replay.subscribed = true;
      } else if (msg.op === "event") {
        const result = applyEvent(replay.folded, msg.event);
        if (result.outcome === "gap") {
          socket.resync(topic, replay.folded.seq);
          return;
        }
        if (result.outcome === "duplicate") return;
        replay.folded = result.view;
      } else return;
      if (ready()) publish(replay.folded);
    },
    () => replay.folded.seq || undefined,
  );
  return { id, published, replay, stop, readers: 0 };
}

function acquire({ socket, sessions }: AppData, id: string) {
  let views = bySocket.get(socket);
  if (!views) {
    views = { live: new Map(), recent: new Map() };
    bySocket.set(socket, views);
  }
  const { live, recent } = views;
  let entry = live.get(id);
  if (!entry) {
    const replay = recent.get(id) ?? { folded: emptySessionView, head: 0, subscribed: false };
    const knownHead = () => untrack(() => sessions.get(id)?.head_seq ?? 0);
    entry = follow(socket, id, replay, knownHead);
    recent.delete(id);
    live.set(id, entry);
  }
  entry.readers++;
  const release = () => {
    if (--entry.readers > 0) return;
    entry.stop();
    live.delete(id);
    recent.set(id, entry.replay);
    if (recent.size > RECENT_LIMIT) recent.delete(recent.keys().next().value!);
  };
  return { entry, release };
}

export function useSessionView(session: Accessor<string | undefined>): {
  view: Accessor<SessionView>;
  caughtUp: Accessor<boolean>;
} {
  const data = useContext(AppDataContext);
  const current = createMemo(session);
  const [active, setActive] = createSignal<LiveView>();
  createEffect(current, (id) => {
    if (id === undefined) {
      setActive(undefined);
      return;
    }
    const { entry, release } = acquire(data, id);
    setActive(entry);
    return release;
  });
  const snapshot = () => {
    const entry = active();
    return entry?.id === current() ? entry?.published() : undefined;
  };
  return { view: () => snapshot() ?? emptySessionView, caughtUp: () => snapshot() !== undefined };
}
