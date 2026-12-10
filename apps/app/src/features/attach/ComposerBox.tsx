// The box to write a message in, shared by a task's conversation and the new-task page: one
// bordered box, the text field on top, then the staged files, then a tool row at the bottom with
// the paperclip first, the caller's controls after it, and the actions on the right. A file
// dropped on the box is staged.
import type { JSX } from "@solidjs/web";
import { AttachButton, AttachChips } from "./Attach";
import type { Staging } from "./staging";

export function ComposerBox(props: {
  staging: Staging;
  /** The text field. */
  children: JSX.Element;
  /** After the paperclip: pickers. */
  tools?: JSX.Element;
  /** On the right of the row: Stop, Send. */
  actions?: JSX.Element;
}) {
  return (
    <div
      data-part="composer"
      class={[
        "flex flex-col gap-2 rounded-box border bg-card px-3 py-2 focus-within:border-accent",
        props.staging.dragging() ? "border-accent" : "border-line",
      ]}
      {...props.staging.drop}
    >
      {props.children}
      <AttachChips staging={props.staging} />
      <div data-part="composer-tools" class="flex flex-wrap items-center gap-2">
        <AttachButton staging={props.staging} />
        {props.tools}
        <span class="flex-1" />
        {props.actions}
      </div>
    </div>
  );
}
