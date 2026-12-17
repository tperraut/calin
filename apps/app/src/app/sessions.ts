import type { Api } from "@calin/client/api/http";
import { TOPIC_SESSIONS, type SocketClient } from "@calin/client/api/socket";
import type { Session } from "@calin/client/gen/Session";
import { createSignal } from "solid-js";
import { messageOf } from "./errors";

/** Replaces the session of the same id, or adds it. */
export function upsertSession(list: readonly Session[], session: Session): Session[] {
  const at = list.findIndex((known) => known.id === session.id);
  if (at < 0) return [...list, session];
  const next = [...list];
  next[at] = session;
  return next;
}

export type SessionsStore = ReturnType<typeof createSessions>;

/**
 * Every session, from `GET /sessions` and kept current by the event socket's `sessions` topic.
 * Each (re)subscription reloads the list, so nothing missed while the socket was down is lost.
 */
export function createSessions(
  api: Pick<
    Api,
    "listSessions" | "setArchived" | "setPinned" | "setAutoResume" | "setAdvisor" | "stopSession"
  >,
  socket: SocketClient,
) {
  const [list, setList] = createSignal<readonly Session[]>([]);
  const [loaded, setLoaded] = createSignal(false);
  const [problem, setProblem] = createSignal<string | undefined>();
  const workListeners = new Set<(repoId: string) => void>();
  const changedAt = new Map<string, number>();
  let revision = 0;

  let loading: Map<string, Session> | undefined;
  const load = async (): Promise<void> => {
    const updates = new Map<string, Session>();
    loading = updates;
    try {
      const sessions = await api.listSessions();
      if (loading !== updates) return;
      const snapshot = new Map(sessions.map((session) => [session.id, session]));
      for (const [id, session] of updates) {
        if (session.head_seq >= (snapshot.get(id)?.head_seq ?? 0)) snapshot.set(id, session);
      }
      setList([...snapshot.values()]);
      setLoaded(true);
      setProblem(undefined);
    } catch (error) {
      if (loading === updates) setProblem(messageOf(error));
    } finally {
      if (loading === updates) loading = undefined;
    }
  };

  /** Shows a change the server accepted at once; the socket's upsert follows. */
  const mark = (id: string, patch: Partial<Session>): void => {
    setList((current) =>
      current.map((session) => (session.id === id ? { ...session, ...patch } : session)),
    );
  };

  /** A per-task option that is on or off: the call, then the field it sets on the session. */
  const option =
    (field: "auto_resume" | "advisor", call: (id: string, enabled: boolean) => Promise<void>) =>
    async (id: string, enabled: boolean): Promise<void> => {
      await call(id, enabled);
      mark(id, { [field]: enabled });
    };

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
        else if (msg.op === "session_upserted") {
          loading?.set(msg.session.id, msg.session);
          setList((current) => upsertSession(current, msg.session));
        } else if (msg.op === "work_changed") {
          changedAt.set(msg.repo_id, ++revision);
          workListeners.forEach((listen) => listen(msg.repo_id));
        }
      });
    },
    trackWorkChanges() {
      const start = revision;
      return (repoId: string) => (changedAt.get(repoId) ?? 0) > start;
    },
    /**
     * Calls `listen` with the repo's catalog id each time the server read its pull requests and
     * they were not what it had before: whoever shows them reads them again. The returned
     * function stops listening.
     */
    onWorkChanged(listen: (repoId: string) => void): () => void {
      workListeners.add(listen);
      return () => void workListeners.delete(listen);
    },
    /** Archives or unarchives a task; shown at once, the socket follows. */
    async setArchived(id: string, archived: boolean): Promise<void> {
      await api.setArchived(id, archived);
      mark(id, { archived });
    },
    /** Pins a task to the top of the list, or unpins it; shown at once, the socket follows. */
    async setPinned(id: string, pinned: boolean): Promise<void> {
      await api.setPinned(id, pinned);
      mark(id, { pinned });
    },
    /** Turns the task's automatic resume at a usage limit on or off; shown at once. */
    setAutoResume: option("auto_resume", api.setAutoResume),
    /** Lets the task's main agent use its advisor, or not, from its next start; shown at once. */
    setAdvisor: option("advisor", api.setAdvisor),
    /**
     * Stops a task and every session it started. The list is read again: the server has
     * cancelled them all by the time it answers. (An interrupt is not read again: its session
     * rests only after the answer, and a list read before that would undo the socket's upsert.)
     */
    async stop(id: string): Promise<void> {
      await api.stopSession(id);
      await load();
    },
  };
}
