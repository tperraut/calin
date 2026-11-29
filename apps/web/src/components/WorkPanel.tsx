import type { JSX } from "@solidjs/web";
import { createUniqueId, Show } from "solid-js";

/**
 * One section of an issue's or a pull request's page: a Surface card with a header bar that
 * names it, says how many it holds, and may carry an action on the right. `flush` lets a list
 * run edge to edge, its rows padding themselves.
 */
export function WorkPanel(props: {
  title: string;
  /** Beside the title, in Pencil: a count or a short summary. */
  count?: string;
  aside?: JSX.Element;
  part?: string;
  flush?: boolean;
  /** Under the body, on Fill: the form that adds to it. */
  footer?: JSX.Element;
  children: JSX.Element;
}) {
  const id = createUniqueId();
  return (
    <section
      aria-labelledby={id}
      data-part={props.part}
      class="min-w-0 overflow-hidden rounded-lg border border-line bg-surface"
    >
      <header class="flex min-h-11 flex-wrap items-center gap-x-2 gap-y-1 border-b border-line px-3 py-1.5 lg:min-h-10">
        <h2 id={id} class="text-sm font-semibold">
          {props.title}
        </h2>
        <Show when={props.count}>
          {(count) => <span class="text-xs text-muted">{count()}</span>}
        </Show>
        <Show when={props.aside}>
          <div class="ml-auto flex items-center gap-2">{props.aside}</div>
        </Show>
      </header>
      <div class={props.flush === true ? "" : "p-3"}>{props.children}</div>
      <Show when={props.footer}>
        <div class="border-t border-line bg-bg p-3">{props.footer}</div>
      </Show>
    </section>
  );
}
