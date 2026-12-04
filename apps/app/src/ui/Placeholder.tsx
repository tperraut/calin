import type { JSX } from "@solidjs/web";
import { Show } from "solid-js";

export type PlaceholderProps = {
  /** What will be here. */
  title: string;
  /** The lot that builds it; absent when none is named yet. */
  lot?: string;
  children?: JSX.Element;
};

/** Marks a part of the shell that another lot fills: says what goes here and who builds it. */
export function Placeholder(props: PlaceholderProps) {
  return (
    <div
      data-placeholder={props.title}
      class="m-3 flex flex-col gap-2 rounded-box border border-dashed border-line p-4 text-muted desk:m-4"
    >
      <strong class="font-semibold text-text">{props.title}</strong>
      <Show when={props.lot} fallback={<span>Built by a later lot.</span>}>
        {(lot) => <span>Built by the {lot()} lot.</span>}
      </Show>
      {props.children}
    </div>
  );
}
