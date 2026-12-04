// The task's Terminal tool. The router imports it from here.
import { Placeholder } from "../../ui/Placeholder";

/** The Terminal tool of `/tasks/:task/terminal`. */
export function TerminalTool(props: { task: string }) {
  return <Placeholder title={`Terminal of task ${props.task}`} />;
}
