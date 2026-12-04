// The task's Artifacts tool. The router imports it from here.
import { Placeholder } from "../../ui/Placeholder";

/** The Artifacts tool of `/tasks/:task/artifacts`. */
export function ArtifactsTool(props: { task: string }) {
  return <Placeholder title={`Artifacts of task ${props.task}`} />;
}
