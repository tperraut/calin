// The task's Ship tool. The router imports it from here.
import { Placeholder } from "../../ui/Placeholder";

/** The Ship tool of `/tasks/:task/ship`. */
export function ShipTool(props: { task: string }) {
  return <Placeholder title={`Ship (ready, review, merge, deploy) of task ${props.task}`} />;
}
