import type { Session } from "@calin/client/gen/Session";
import type { SessionDetail } from "@calin/client/gen/SessionDetail";
import type { SessionRepo } from "@calin/client/gen/SessionRepo";
import { createEffect, createSignal, useContext, type Accessor } from "solid-js";
import { AppDataContext } from "./data";
import { messageOf } from "./errors";

/** What moves when a session may have changed: its status and its newest event. */
export const sessionVersion = (session: Session | undefined): string =>
  session === undefined ? "" : `${session.status}:${session.head_seq}:${session.updated_at}`;

/**
 * A task's session in full (`GET /sessions/{id}`): its repos and worktrees, its agents. Read
 * again when the task list says the session moved.
 */
export function useSessionDetail(task: Accessor<string>): {
  detail: Accessor<SessionDetail | undefined>;
  problem: Accessor<string | undefined>;
} {
  const { api, sessions } = useContext(AppDataContext);
  const [detail, setDetail] = createSignal<SessionDetail | undefined>();
  const [problem, setProblem] = createSignal<string | undefined>();
  createEffect(
    () => [task(), sessionVersion(sessions.get(task()))] as const,
    ([id]) => {
      let current = true;
      api.getSession(id).then(
        (read) => {
          if (!current) return;
          setDetail(read);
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
  return { detail, problem };
}

/**
 * The repos (and so the worktrees) of several sessions, each session's detail read once: what a
 * list across a task's tree needs to open its files and worktrees in an editor.
 */
export function useSessionRepos(
  ids: Accessor<readonly string[]>,
): (sessionId: string) => readonly SessionRepo[] | undefined {
  const { api } = useContext(AppDataContext);
  const [repos, setRepos] = createSignal<Readonly<Record<string, readonly SessionRepo[]>>>({});
  const asked = new Set<string>();
  createEffect(ids, (wanted) => {
    for (const id of wanted) {
      if (asked.has(id)) continue;
      asked.add(id);
      api.getSession(id).then(
        (detail) => setRepos((was) => ({ ...was, [id]: detail.repos })),
        () => asked.delete(id),
      );
    }
  });
  return (sessionId) => repos()[sessionId];
}

/**
 * What moves when anything in a task's tree may have changed: the version of each session of the
 * task (the task itself and the sessions it dispatched), for what is read across the tree.
 */
export const taskTreeVersion = (sessions: readonly Session[], task: string): string =>
  sessions
    .filter((session) => session.root_session_id === task)
    .map(sessionVersion)
    .join("|");
