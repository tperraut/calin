import type { Session } from "@calin/client/gen/Session";
import { useContext, type Accessor } from "solid-js";
import { AppDataContext } from "../../app/data";
import { createTaskChanges, type TaskChanges } from "./changes";

/** What moves when a session may have changed files: its status and its newest event. */
export const sessionVersion = (session: Session | undefined): string =>
  session === undefined ? "" : `${session.status}:${session.head_seq}:${session.updated_at}`;

/** The task's changes, read again when the task list says the session moved. */
export function useTaskChanges(task: Accessor<string>): TaskChanges {
  const { api, sessions } = useContext(AppDataContext);
  return createTaskChanges(api, task, () => sessionVersion(sessions.get(task())));
}
