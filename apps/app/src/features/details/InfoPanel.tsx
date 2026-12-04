// The right panel's Info tab: steps, to-dos, pull requests, issue, artifacts (a later lot).
import { Placeholder } from "../../ui/Placeholder";

/** The right panel's Info tab (the default one). */
export function InfoPanel(props: { task: string }) {
  return (
    <Placeholder
      title={`Info of task ${props.task}: steps, to do, pull requests, issue, artifacts`}
    />
  );
}
