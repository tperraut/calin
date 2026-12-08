import type { JSX } from "@solidjs/web";

/**
 * A short tag; `color` (a token, `var(--c-…)`) colours its text and its outline. With `tint` it
 * also gets a faint background and a softer outline of that colour, as GitHub's project tables
 * show a single-select value.
 */
export function Chip(props: {
  color?: string;
  tint?: boolean;
  class?: string;
  children: JSX.Element;
}) {
  return (
    <span
      class={[
        "inline-flex flex-none items-center gap-1 whitespace-nowrap rounded-chip border border-line px-2 py-1 text-label text-muted desk:py-0 desk:leading-5",
        props.class,
      ]}
      style={
        props.color === undefined
          ? undefined
          : props.tint === true
            ? {
                color: props.color,
                "background-color": `color-mix(in srgb, ${props.color} 15%, transparent)`,
                "border-color": `color-mix(in srgb, ${props.color} 40%, transparent)`,
              }
            : { color: props.color, "border-color": props.color }
      }
    >
      {props.children}
    </span>
  );
}
