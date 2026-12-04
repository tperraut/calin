import { ariaBool } from "./aria";
import type { JSX } from "@solidjs/web";
import { Show } from "solid-js";
import { FoldArrow } from "./Section";

export type SubSectionProps = {
  title: string;
  count?: JSX.Element;
  /** A colour point after the title (a token), with what it means for screen readers. */
  dot?: { color: string; label: string };
  open: boolean;
  onToggle: () => void;
  children: JSX.Element;
};

/** A foldable group inside a section: title, colour point, count and arrow, with a line under it. */
export function SubSection(props: SubSectionProps) {
  return (
    <div role="group" aria-label={props.title}>
      <button
        type="button"
        aria-expanded={ariaBool(props.open)}
        onClick={() => props.onToggle()}
        class="flex min-h-11 w-full items-center justify-between gap-2 border-t border-divider bg-panel px-3 pt-4 pb-2 text-caption uppercase text-muted hover:text-text desk:min-h-0 desk:border-t-0 desk:border-b desk:bg-transparent desk:pt-3"
      >
        <span class="flex items-center gap-2">
          <span>{props.title}</span>
          <Show when={props.dot}>
            {(dot) => (
              <span
                role="img"
                aria-label={dot().label}
                class="inline-block size-2 flex-none rounded-full"
                style={{ background: dot().color }}
              />
            )}
          </Show>
        </span>
        <span class="flex items-center gap-1">
          {props.count}
          <FoldArrow open={props.open} />
        </span>
      </button>
      <Show when={props.open}>{props.children}</Show>
    </div>
  );
}
