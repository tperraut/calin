import type { Api } from "@calin/client/api/http";
import { TOPIC_SESSIONS, type SocketClient } from "@calin/client/api/socket";
import type { Session } from "@calin/client/gen/Session";
import { createSignal } from "solid-js";

/** Replaces the session of the same id, or adds it. */
export function upsertSession(list: readonly Session[], session: Session): Session[] {
  const at = list.findIndex((known) => known.id === session.id);
  if (at < 0) return [...list, session];
  const next = [...list];
  next[at] = session;
  return next;
}

const messageOf = (error: unknown): string =>
  error instanceof Error ? error.message : String(error);

export type SessionsStore = ReturnType<typeof createSessions>;

/**
 * Every session, from `GET /sessions` and kept current by the event socket's `sessions` topic.
 * Each (re)subscription reloads the list, so nothing missed while the socket was down is lost.
 */
export function createSessions(
  api: Pick<Api, "listSessions" | "setArchived">,
  socket: SocketClient,
) {
  const [list, setList] = createSignal<readonly Session[]>([]);
  const [loaded, setLoaded] = createSignal(false);
  const [problem, setProblem] = createSignal<string | undefined>();

  const load = (): Promise<void> =>
    api.listSessions().then(
      (sessions) => {
        setList(sessions);
        setLoaded(true);
        setProblem(undefined);
      },
      (error: unknown) => {
        setProblem(messageOf(error));
      },
    );

  return {
    list,
    loaded,
    /** Why the list could not be read, until it can. */
    problem,
    get: (id: string): Session | undefined => list().find((session) => session.id === id),
    /** Loads the list and follows it live; the returned function stops following. */
    start(): () => void {
      void load();
      return socket.subscribe(TOPIC_SESSIONS, (msg) => {
        if (msg.op === "subscribed") void load();
        else if (msg.op === "session_upserted")
          setList((current) => upsertSession(current, msg.session));
      });
    },
    /** Archives or unarchives a task; the socket's upsert follows, this shows it at once. */
    async setArchived(id: string, archived: boolean): Promise<void> {
      await api.setArchived(id, archived);
      setList((current) =>
        current.map((session) => (session.id === id ? { ...session, archived } : session)),
      );
    },
  };
}
