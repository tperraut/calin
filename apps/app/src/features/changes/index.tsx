// The Changes lot's screens: the task's Changes tool and the right panel's Changes tab.
import { Placeholder } from "../../ui/Placeholder";

/** The Changes tool of `/tasks/:task/changes`. */
export function ChangesTool(props: { task: string }) {
  return <Placeholder title={`Changes of task ${props.task}`} lot="Changes" />;
}

/** The right panel's Changes tab (`?panel=changes`). */
export function ChangesPanel(props: { task: string }) {
  return <Placeholder title={`Changed files of task ${props.task}`} lot="Changes" />;
}
