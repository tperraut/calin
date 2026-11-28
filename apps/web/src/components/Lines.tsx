/** Lines added and removed: green and red on screen, in words for whoever hears it. */
export function Lines(props: { added: number; removed: number; class?: string }) {
  return (
    <span class={["shrink-0 font-mono text-xs whitespace-nowrap", props.class]}>
      <span aria-hidden="true">
        <span class="text-tone-success">+{props.added}</span>{" "}
        <span class="text-tone-danger">−{props.removed}</span>
      </span>
      <span class="sr-only">
        {props.added} added, {props.removed} removed
      </span>
    </span>
  );
}
