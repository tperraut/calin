import { ariaBool } from "./aria";
import type { JSX } from "@solidjs/web";
import { Show } from "solid-js";
import { Icon } from "./Icon";

export type SectionProps = {
  title: string;
  /** On the right of the title, before the arrow: a count or a short note ("set by planner"). */
  count?: JSX.Element;
  /** Given with `onToggle`, the section folds; without, it is always open. */
  open?: boolean;
  onToggle?: () => void;
  class?: string;
  children: JSX.Element;
};

const HEADER =
  "flex w-full items-center justify-between gap-2 bg-window px-3 py-3 text-caption uppercase text-muted desk:py-2";

/** The arrow after a foldable title: down when open, right when folded. */
export function FoldArrow(props: { open: boolean }) {
  return <Icon name={props.open ? "unfolded" : "folded"} size={16} />;
}

/** An outlined box with a title bar: title, count and fold arrow. Every section of a panel is one. */
export function Section(props: SectionProps) {
  const open = () => props.onToggle === undefined || props.open !== false;
  const right = () => (
    <span class="flex items-center gap-1">
      {props.count}
      <Show when={props.onToggle !== undefined}>
        <FoldArrow open={open()} />
      </Show>
    </span>
  );
  return (
    <section
      aria-label={props.title}
      class={[
        "mx-3 my-2 overflow-hidden rounded-box border border-line desk:mx-2 desk:my-1",
        props.class,
      ]}
    >
      <Show
        when={props.onToggle}
        fallback={
          <div class={HEADER}>
            <span>{props.title}</span>
            {right()}
          </div>
        }
      >
        {(toggle) => (
          <button
            type="button"
            class={[HEADER, "hover:text-text"]}
            aria-expanded={ariaBool(open())}
            onClick={() => toggle()()}
          >
            <span>{props.title}</span>
            {right()}
          </button>
        )}
      </Show>
      <Show when={open()}>{props.children}</Show>
    </section>
  );
}
