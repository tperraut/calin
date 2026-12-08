import type { JSX } from "@solidjs/web";
import { Show } from "solid-js";
import { absolutePath, externalEditorGap, type EditorTarget } from "../../model/externalEditor";
import { OpenIn } from "./OpenIn";

/**
 * A path with its two actions, Open in Zed and Open in VS Code. `children` is how the path is
 * written (the path itself by default). Where the browser is not on the computer that runs
 * Calin, an editor link cannot work: the path stays text.
 */
export function PathLink(props: { target: EditorTarget; children?: JSX.Element }) {
  const written = () =>
    props.children ?? (
      <>
        {props.target.path}
        {props.target.line === undefined ? "" : `:${props.target.line}`}
      </>
    );
  return (
    <Show when={externalEditorGap() === undefined} fallback={written()}>
      {/* Inline, so a long path breaks where its box ends instead of running out of it; the two
          buttons stay together after its last character. */}
      <span class="wrap-anywhere" title={absolutePath(props.target)}>
        {written()}
        <span class="ml-1 inline-flex items-center gap-1 align-middle whitespace-nowrap">
          <OpenIn editor="zed" target={props.target} plain />
          <OpenIn editor="vscode" target={props.target} plain />
        </span>
      </span>
    </Show>
  );
}
