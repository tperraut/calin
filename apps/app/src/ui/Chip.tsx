import type { JSX } from "@solidjs/web";

/** A short tag; `color` (a token, `var(--c-…)`) colours its text and its outline. */
export function Chip(props: { color?: string; class?: string; children: JSX.Element }) {
  return (
    <span
      class={[
        "inline-flex flex-none items-center gap-1 whitespace-nowrap rounded-chip border border-line px-2 py-1 text-label text-muted desk:py-0 desk:leading-5",
        props.class,
      ]}
      style={
        props.color === undefined ? undefined : { color: props.color, "border-color": props.color }
      }
    >
      {props.children}
    </span>
  );
}
