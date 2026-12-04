import { Show } from "solid-js";

/** Lines added (green) and removed (red); a zero is left out. `class` sets the size (mono text by default). */
export function LineCounts(props: { added: number; removed: number; class?: string }) {
  return (
    <span
      class={["inline-flex flex-none items-center gap-2 font-code", props.class ?? "text-mono"]}
    >
      <Show when={props.added > 0}>
        <span class="text-diff-added">+{props.added}</span>
      </Show>
      <Show when={props.removed > 0}>
        <span class="text-diff-removed">−{props.removed}</span>
      </Show>
    </span>
  );
}
