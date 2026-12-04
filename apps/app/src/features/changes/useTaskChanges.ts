import { useContext, type Accessor } from "solid-js";
import { AppDataContext } from "../../app/data";
import { sessionVersion } from "../../app/sessionDetail";
import { createTaskChanges, type TaskChanges } from "./changes";

/** The task's changes, read again when the task list says the session moved. */
export function useTaskChanges(task: Accessor<string>): TaskChanges {
  const { api, sessions } = useContext(AppDataContext);
  return createTaskChanges(api, task, () => sessionVersion(sessions.get(task())));
}
