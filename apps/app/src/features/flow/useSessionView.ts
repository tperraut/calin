import { sessionTopic } from "@calin/client/api/socket";
import { applyEvent, emptySessionView, type SessionView } from "@calin/client/sessionView";
import { createEffect, createMemo, createSignal, useContext, type Accessor } from "solid-js";
import { AppDataContext } from "../../app/data";

/**
 * A session's events folded as both apps fold them (@calin/client/sessionView): replayed from
 * the start, then live, item deltas included. A gap asks the server to replay from where the
 * fold stands.
 */
export function useSessionView(session: Accessor<string | undefined>): {
  view: Accessor<SessionView>;
  /** The replay reached the newest event the server had when it was asked. */
  caughtUp: Accessor<boolean>;
} {
  const { socket } = useContext(AppDataContext);
  const [view, setView] = createSignal<SessionView>(emptySessionView);
  // The session whose replay is complete: a change of session is not caught up at once, before
  // the effect below starts its fold.
  const [caughtUpFor, setCaughtUpFor] = createSignal<string | undefined>();
  // Effects do not compare: only a change of session starts the fold again.
  const current = createMemo(session);
  createEffect(current, (id) => {
    let folded = emptySessionView;
    // Unknown until the server says the replay is complete: it sends the replay first (ws.rs).
    let head: number | undefined;
    setView(folded);
    setCaughtUpFor(undefined);
    if (id === undefined) return;
    const topic = sessionTopic(id);
    return socket.subscribe(
      topic,
      (msg) => {
        if (msg.op === "subscribed") {
          head = msg.head_seq;
          if (folded.seq >= head) setCaughtUpFor(id);
          return;
        }
        if (msg.op !== "event") return;
        const result = applyEvent(folded, msg.event);
        if (result.outcome === "gap") {
          socket.resync(topic, folded.seq);
          return;
        }
        if (result.outcome === "duplicate") return;
        folded = result.view;
        setView(folded);
        if (head !== undefined && folded.seq >= head) setCaughtUpFor(id);
      },
      () => (folded.seq === 0 ? undefined : folded.seq),
    );
  });
  const caughtUp = () => caughtUpFor() !== undefined && caughtUpFor() === current();
  return { view, caughtUp };
}
