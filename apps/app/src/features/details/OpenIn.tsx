import { IconButton } from "../../ui/IconButton";
import { EDITOR_NAME, externalEditorGap, type ExternalEditor } from "../../model/externalEditor";

/** Zed or VS Code: its own mark, its tooltip, and why it cannot open the worktree yet. */
export function OpenIn(props: { editor: ExternalEditor }) {
  const name = () => EDITOR_NAME[props.editor];
  const gap = () => externalEditorGap(props.editor);
  return (
    <IconButton
      icon={props.editor}
      variant="boxed"
      size={14}
      label={`Open in ${name()}`}
      tooltip={gap() === undefined ? `Open in ${name()}` : `Open in ${name()}: ${gap()}`}
      disabled={gap() !== undefined}
    />
  );
}
