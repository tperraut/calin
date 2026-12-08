import { IconButton } from "../../ui/IconButton";
import {
  EDITOR_NAME,
  editorUrl,
  externalEditorGap,
  type EditorTarget,
  type ExternalEditor,
} from "../../model/externalEditor";

/** Zed and VS Code for a worktree: where a repo's line lets the user open it. */
export function Editors(props: { path: string | undefined; plain?: boolean }) {
  const target = () => (props.path === undefined ? undefined : { path: props.path });
  return (
    <>
      <OpenIn editor="zed" target={target()} plain={props.plain} />
      <OpenIn editor="vscode" target={target()} plain={props.plain} />
    </>
  );
}

/**
 * Zed or VS Code: its own mark and tooltip. Given the `target` (a worktree, a file, a file at a
 * line) it is the editor's link; it is disabled, with the reason, where a link cannot work.
 */
export function OpenIn(props: { editor: ExternalEditor; target?: EditorTarget; plain?: boolean }) {
  const name = () => EDITOR_NAME[props.editor];
  const url = () =>
    props.target === undefined ? undefined : editorUrl(props.editor, props.target);
  const gap = () =>
    externalEditorGap() ?? (url() === undefined ? "there is no path to open" : undefined);
  return (
    <IconButton
      icon={props.editor}
      variant={props.plain === true ? "plain" : "boxed"}
      size={props.plain === true ? 12 : 14}
      label={`Open in ${name()}`}
      tooltip={gap() === undefined ? `Open in ${name()}` : `Open in ${name()}: ${gap()}`}
      disabled={gap() !== undefined}
      href={gap() === undefined ? url() : undefined}
    />
  );
}
