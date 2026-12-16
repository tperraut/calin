import type { JSX } from "@solidjs/web";
import { Show } from "solid-js";

export type RowProps = {
  /** A link to an address of the app; else `onClick` makes it a button, else it is plain. */
  href?: string;
  onClick?: (event: MouseEvent) => void;
  selected?: boolean;
  class?: string;
  children: JSX.Element;
};

const BASE =
  "flex min-h-11 w-full items-center gap-2 border-t border-divider bg-panel px-3 py-3 text-body text-text desk:min-h-8 desk:border-t-0 desk:py-2";
/** The look of the selected line of a list: marked on its left edge. */
export const SELECTED = "bg-selected shadow-[inset_2px_0_0_var(--c-accent)]";

/** One line of a list: a link, a button or plain text; the selected one is marked on its left edge. */
export function Row(props: RowProps) {
  const classes = (interactive: boolean) => [
    BASE,
    { "hover:bg-card": interactive && props.selected !== true },
    { [SELECTED]: props.selected === true },
    props.class,
  ];
  return (
    <Show
      when={props.href}
      fallback={
        <Show when={props.onClick} fallback={<div class={classes(false)}>{props.children}</div>}>
          {(onClick) => (
            <button type="button" class={classes(true)} onClick={(event) => onClick()(event)}>
              {props.children}
            </button>
          )}
        </Show>
      }
    >
      {(href) => (
        <a
          href={href()}
          class={classes(true)}
          aria-current={props.selected === true ? "page" : undefined}
        >
          {props.children}
        </a>
      )}
    </Show>
  );
}
