// The box to write a message in, shared by a task's conversation and the new-task page: one
// bordered box, the text field on top, then the staged files, then a tool row at the bottom with
// the paperclip first, the caller's controls after it, and the actions on the right. A file
// dropped on the box is staged. A box can be `resizable`: a handle on its top edge sets the height
// of the text field, kept in this browser (desk only; a phone has no handle and the default).
import type { JSX } from "@solidjs/web";
import { Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { FormFactorContext } from "../../app/formFactor";
import { PanelSplitter } from "../../app/panels";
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
  /** The text field takes its height from `--composer-height`, which this box sets. */
  resizable?: boolean;
}) {
  const { ui } = useContext(AppDataContext);
  const { desk } = useContext(FormFactorContext);
  const sized = () => props.resizable === true && desk();
  return (
    <div
      data-part="composer"
      class={[
        "relative flex flex-col gap-2 rounded-box border bg-card px-3 py-2 focus-within:border-accent",
        props.staging.dragging() ? "border-accent" : "border-line",
      ]}
      style={sized() ? { "--composer-height": `${ui.panelSize("composer")}px` } : undefined}
      {...props.staging.drop}
    >
      <Show when={sized()}>
        <div class="absolute inset-x-0 top-0">
          <PanelSplitter side="composer" />
        </div>
      </Show>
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
