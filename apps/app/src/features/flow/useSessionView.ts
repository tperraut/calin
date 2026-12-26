import { sessionTopic, type SocketClient } from "@calin/client/api/socket";
import type { Event } from "@calin/client/gen/Event";
import {
  applyEvent,
  applyEvents,
  conversationView,
  emptySessionView,
  type SessionView,
} from "@calin/client/sessionView";
import {
  createEffect,
  createMemo,
  createSignal,
  untrack,
  useContext,
  type Accessor,
} from "solid-js";
import { AppDataContext, type AppData } from "../../app/data";
import { messageOf } from "../../app/errors";

const RECENT_LIMIT = 4;
type Replay = { folded: SessionView; head: number; subscribed: boolean; older: boolean };
type LiveView = ReturnType<typeof follow>;
type Views = { live: Map<string, LiveView>; recent: Map<string, Replay> };
const bySocket = new WeakMap<SocketClient, Views>();

function follow(
  data: AppData,
  id: string,
  replay: Replay,
  knownHead: Accessor<number>,
  cold: boolean,
) {
  const { socket, api } = data;
  const topic = sessionTopic(id);
  const advanceHead = (seq = 0) => {
    replay.head = Math.max(replay.head, knownHead(), seq);
  };
  advanceHead();
  if (socket.state() === "reconnecting") replay.subscribed = false;
  const ready = () => replay.subscribed && replay.folded.seq >= replay.head;
  const [published, publish] = createSignal(ready() ? replay.folded : undefined);
  const [hasOlder, setOlder] = createSignal(replay.older);
  let closed = false;
  let unsubscribe: (() => void) | undefined;
  let tail: Event[] | undefined;
  let loading: Promise<boolean> | undefined;

  const subscribe = () =>
    socket.subscribe(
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
          tail?.push(msg.event);
          replay.folded = result.view;
        } else return;
        if (ready()) publish(replay.folded);
      },
      () => replay.folded.seq || undefined,
    );
  const readSnapshot = async () => {
    try {
      const read = await api.getConversation(id);
      if (closed) return;
      return { read, view: conversationView(id, read) };
    } catch {
      return undefined;
    }
  };
  const start = async () => {
    const snapshot = await readSnapshot();
    if (closed) return;
    if (snapshot) {
      const { read, view } = snapshot;
      replay.folded = view;
      advanceHead(read.head_seq);
      replay.subscribed = true;
      replay.older = read.has_older;
      setOlder(read.has_older);
      if (ready()) publish(replay.folded);
    }
    if (!closed) unsubscribe = subscribe();
  };
  if (cold) void start();
  else unsubscribe = subscribe();

  const expand = async () => {
    const live: Event[] = [];
    tail = live;
    try {
      const read = await api.getConversation(id, true);
      if (closed) return false;
      if (read.has_older || read.recent_from !== 1 || read.events.length !== read.head_seq)
        throw new Error("Incomplete conversation history");
      const result = applyEvents(conversationView(id, read), live);
      if (result.outcome === "gap" || result.view.seq < replay.folded.seq)
        throw new Error("Missing conversation events");
      replay.folded = result.view;
      replay.older = false;
      setOlder(false);
      publish(result.view);
      return true;
    } catch (error) {
      if (!closed)
        data.toasts.show({
          tone: "error",
          text: "Could not read older messages",
          lines: [messageOf(error)],
        });
      return false;
    } finally {
      tail = undefined;
      loading = undefined;
    }
  };
  const loadOlder = () => (replay.older ? (loading ??= expand()) : Promise.resolve(true));
  const stop = () => {
    closed = true;
    unsubscribe?.();
  };
  return { id, published, replay, stop, readers: 0, hasOlder, loadOlder };
}

function acquire(data: AppData, id: string) {
  const { socket, sessions } = data;
  let views = bySocket.get(socket);
  if (!views) {
    views = { live: new Map(), recent: new Map() };
    bySocket.set(socket, views);
  }
  const { live, recent } = views;
  let entry = live.get(id);
  if (!entry) {
    const replay = recent.get(id) ?? {
      folded: emptySessionView,
      head: 0,
      subscribed: false,
      older: false,
    };
    const knownHead = () => untrack(() => sessions.get(id)?.head_seq ?? 0);
    const head = untrack(() => sessions.get(id)?.head_seq);
    const cold = !replay.subscribed && replay.folded.seq === 0;
    entry = follow(data, id, replay, knownHead, cold && (head === undefined || head > 60));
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
  hasOlder: Accessor<boolean>;
  loadOlder: () => Promise<boolean>;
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
  return {
    view: () => snapshot() ?? emptySessionView,
    caughtUp: () => snapshot() !== undefined,
    hasOlder: () => snapshot() !== undefined && active()?.hasOlder() === true,
    loadOlder: () =>
      untrack(() => {
        const entry = active();
        return entry && entry.id === current() ? entry.loadOlder() : Promise.resolve(false);
      }),
  };
}
