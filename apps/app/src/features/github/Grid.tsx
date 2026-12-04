import type { JSX } from "@solidjs/web";

/** A bordered card for a table. */
export function Grid(props: { label: string; children: JSX.Element }) {
  return (
    <div
      role="table"
      aria-label={props.label}
      class="overflow-hidden rounded-box border border-line bg-card"
    >
      {props.children}
    </div>
  );
}

/**
 * One row of a table on the desk: `columns` is the grid template (`56px minmax(0,1fr) 88px`),
 * the header row is the one with `head`.
 */
export function GridRow(props: { columns: string; head?: boolean; children: JSX.Element }) {
  return (
    <div
      role="row"
      style={{ "grid-template-columns": props.columns }}
      class={[
        "grid items-center gap-3 px-4 py-2",
        props.head === true ? "text-caption uppercase text-muted" : "border-t border-line",
      ]}
    >
      {props.children}
    </div>
  );
}

/** One cell; the header row's cells are column headers. */
export function Cell(props: { head?: boolean; class?: string; children?: JSX.Element }) {
  return (
    <div
      role={props.head === true ? "columnheader" : "cell"}
      class={["min-w-0 break-words", props.class]}
    >
      {props.children}
    </div>
  );
}
