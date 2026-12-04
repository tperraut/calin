// The right panel's Info and Files tabs of a task (steps, to-dos, pull requests, issue,
// artifacts; worktrees and attached files).
import { Placeholder } from "../../ui/Placeholder";

/** The right panel's Info tab (the default one). */
export function InfoPanel(props: { task: string }) {
  return (
    <Placeholder
      title={`Info of task ${props.task}: steps, to do, pull requests, issue, artifacts`}
    />
  );
}

/** The right panel's Files tab (`?panel=files`). */
export function FilesPanel(props: { task: string }) {
  return <Placeholder title={`Worktrees and attached files of task ${props.task}`} />;
}
