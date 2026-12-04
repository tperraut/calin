import type { Session } from "@calin/client/gen/Session";
import type { SessionDetail } from "@calin/client/gen/SessionDetail";
import { createEffect, createSignal, useContext, type Accessor } from "solid-js";
import { AppDataContext } from "./data";

/** What moves when a session may have changed: its status and its newest event. */
export const sessionVersion = (session: Session | undefined): string =>
  session === undefined ? "" : `${session.status}:${session.head_seq}:${session.updated_at}`;

const messageOf = (error: unknown): string =>
  error instanceof Error ? error.message : String(error);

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
