/** Lines added and removed: green and red on screen, in words for whoever hears it. */
export function Lines(props: { added: number; removed: number; class?: string }) {
  return (
    <span class={["shrink-0 font-mono text-xs whitespace-nowrap", props.class]}>
      <span aria-hidden="true">
        {/* A zero is nothing to see: Pencil, not a status color. */}
        <span class={props.added === 0 ? "text-muted" : "text-tone-success"}>
          +{props.added}
        </span>{" "}
        <span class={props.removed === 0 ? "text-muted" : "text-tone-danger"}>
          −{props.removed}
        </span>
      </span>
      <span class="sr-only">
        {props.added} added, {props.removed} removed
      </span>
    </span>
  );
}
