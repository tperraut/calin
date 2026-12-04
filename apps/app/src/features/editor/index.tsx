// The task's Editor tool. The router imports it from here.
import { Placeholder } from "../../ui/Placeholder";

/** The Editor tool of `/tasks/:task/editor`. */
export function EditorTool(props: { task: string }) {
  return <Placeholder title={`Editor of task ${props.task}`} />;
}
