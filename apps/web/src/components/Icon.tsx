import { For } from "solid-js";

// Calin's own icons: drawn here on a 24-unit grid with one 1.5 px stroke, round
// ends, no fill, in the text's color. No icon library: DESIGN.md "Icons".

/** A circle as a path, so every icon is a list of `d` strings. */
const circle = (cx: number, cy: number, r: number): string =>
  `M${cx - r} ${cy}a${r} ${r} 0 1 0 ${2 * r} 0a${r} ${r} 0 1 0 ${-2 * r} 0`;

const paths = {
  plus: ["M12 5v14", "M5 12h14"],
  close: ["M6 6l12 12", "M18 6 6 18"],
  attach: [
    "M19.5 11.5l-7.6 7.6a5 5 0 0 1-7.1-7.1l8-8a3.3 3.3 0 0 1 4.7 4.7l-8 8a1.7 1.7 0 0 1-2.4-2.4l7.4-7.4",
  ],
  file: [
    "M13.5 3.5H7A1.5 1.5 0 0 0 5.5 5v14A1.5 1.5 0 0 0 7 20.5h10a1.5 1.5 0 0 0 1.5-1.5V8.5z",
    "M13.5 3.5v5h5",
  ],
  trash: ["M4.5 7h15", "M9.5 7V4.5h5V7", "M6.5 7l1 13h9l1-13", "M10 11v5.5", "M14 11v5.5"],
  check: ["M5 12.5l4.5 4.5L19 7"],
  chevronDown: ["M6 9.5l6 6 6-6"],
  chevronUp: ["M6 14.5l6-6 6 6"],
  chevronRight: ["M9.5 6l6 6-6 6"],
  menu: ["M4 7h16", "M4 12h16", "M4 17h16"],
  /** The primary repo: the one the session started from. */
  folder: ["M3.5 7V18a1 1 0 0 0 1 1h15a1 1 0 0 0 1-1V9a1 1 0 0 0-1-1h-8l-2-2.5h-5a1 1 0 0 0-1 1z"],
  up: ["M12 19V5", "M6 11l6-6 6 6"],
  home: ["M4.5 10.5 12 4.5l7.5 6V19a1 1 0 0 1-1 1H15v-5.5H9V20H5.5a1 1 0 0 1-1-1z"],
  /** A repo attached read only. */
  eye: ["M2.5 12S6 5.5 12 5.5 21.5 12 21.5 12 18 18.5 12 18.5 2.5 12 2.5 12z", circle(12, 12, 3)],
  /** A repo edited in place. */
  pencil: ["M14.5 5.5l4 4", "M16.5 3.5l4 4L9 19H5v-4z"],
  repo: [
    "M4 6.5A2.5 2.5 0 0 1 6.5 4H20v13H6.5A2.5 2.5 0 0 0 4 19.5z",
    "M4 19.5A2.5 2.5 0 0 0 6.5 22H20v-5",
  ],
  branch: [
    circle(7, 5.5, 2),
    circle(7, 18.5, 2),
    circle(17, 7.5, 2),
    "M7 7.5v9",
    "M17 9.5c0 4.5-10 3-10 7",
  ],
  pullRequest: [
    circle(6.5, 5.5, 2),
    circle(6.5, 18.5, 2),
    circle(17.5, 18.5, 2),
    "M6.5 7.5v9",
    "M17.5 16.5V10a3 3 0 0 0-3-3H11",
    "M13.5 4.5 11 7l2.5 2.5",
  ],
  /** A draft pull request: the open one with its target still dotted. */
  pullRequestDraft: [
    circle(6.5, 5.5, 2),
    circle(6.5, 18.5, 2),
    circle(17.5, 18.5, 2),
    "M6.5 7.5v9",
    "M17.5 8v.01",
    "M17.5 12v.01",
  ],
  /** A merged pull request: its branch joined back. */
  merged: [
    circle(6.5, 5.5, 2),
    circle(6.5, 18.5, 2),
    circle(17.5, 13, 2),
    "M6.5 7.5v9",
    "M6.5 7.5c0 3.5 3 5.5 9 5.5",
  ],
  /** A pull request closed without a merge. */
  pullRequestClosed: [
    circle(6.5, 5.5, 2),
    circle(6.5, 18.5, 2),
    circle(17.5, 18.5, 2),
    "M6.5 7.5v9",
    "M17.5 11.5v5",
    "M15 4.5l5 5",
    "M20 4.5l-5 5",
  ],
  refresh: ["M19.5 12a7.5 7.5 0 1 1-2.2-5.3", "M19.5 4v4.5H15"],
  external: ["M14 4h6v6", "M20 4l-9 9", "M18 14v5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h5"],
  issue: [circle(12, 12, 8.5), circle(12, 12, 1.5)],
  /** An issue closed as completed: the ring with a check. */
  issueClosed: [circle(12, 12, 8.5), "M8.5 12.5l2.5 2.5 4.5-5"],
  /** An issue closed as not planned: the ring struck through. */
  issueSkipped: [circle(12, 12, 8.5), "M6 18 18 6"],
  /** A link between a session and an issue or a pull request: two chain links. */
  link: [
    "M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1",
    "M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1",
  ],
  /** GitHub work: a tray of things to pick up. */
  work: [
    "M3.5 13.5h5l1.5 2.5h4l1.5-2.5h5",
    "M3.5 13.5 6 5.5h12l2.5 8V19a1 1 0 0 1-1 1h-15a1 1 0 0 1-1-1z",
  ],
  workflow: ["M4 4.5h5v5H4z", "M15 14.5h5v5h-5z", "M9 7h3.5a2.5 2.5 0 0 1 2.5 2.5v5"],
  runner: [
    "M3.5 5.5a1 1 0 0 1 1-1h15a1 1 0 0 1 1 1v13a1 1 0 0 1-1 1h-15a1 1 0 0 1-1-1z",
    "M7.5 9.5l3 2.5-3 2.5",
    "M12.5 15h4",
  ],
  model: [
    "M7 7h10v10H7z",
    "M10 4v3",
    "M14 4v3",
    "M10 17v3",
    "M14 17v3",
    "M4 10h3",
    "M4 14h3",
    "M17 10h3",
    "M17 14h3",
  ],
  shield: ["M12 3.5l7 2.8v5.4c0 4.2-2.9 7.3-7 8.8-4.1-1.5-7-4.6-7-8.8V6.3z"],
  automation: ["M13 3 5.5 13.5h6L10.5 21 18.5 10.5h-6z"],
  usage: ["M5.5 20v-8", "M12 20V5", "M18.5 20v-5"],
  settings: ["M4 7h9", "M19 7h1", "M4 17h3", "M11 17h9", circle(16, 7, 2.5), circle(9, 17, 2.5)],
  sidebar: [
    "M3.5 5.5a1 1 0 0 1 1-1h15a1 1 0 0 1 1 1v13a1 1 0 0 1-1 1h-15a1 1 0 0 1-1-1z",
    "M9.5 4.5v15",
  ],
  sun: [
    circle(12, 12, 4),
    "M12 2.5v2",
    "M12 19.5v2",
    "M2.5 12h2",
    "M19.5 12h2",
    "M5.3 5.3l1.4 1.4",
    "M17.3 17.3l1.4 1.4",
    "M5.3 18.7l1.4-1.4",
    "M17.3 6.7l1.4-1.4",
  ],
  moon: ["M19.5 14.5A8 8 0 0 1 9.5 4.5a8 8 0 1 0 10 10z"],
  system: [
    "M3.5 5.5a1 1 0 0 1 1-1h15a1 1 0 0 1 1 1v9a1 1 0 0 1-1 1h-15a1 1 0 0 1-1-1z",
    "M8 20h8",
    "M12 15.5V20",
  ],
  sessions: [
    "M8.5 6.5h11",
    "M8.5 12h11",
    "M8.5 17.5h11",
    "M4.5 6.5h.01",
    "M4.5 12h.01",
    "M4.5 17.5h.01",
  ],
  // The kinds of workflow node (workflows spec, section 3); check, loop (refresh) and ship
  // (pull request) reuse the icons above.
  start: ["M8 5.5v13l10-6.5z"],
  end: ["M6.5 6.5h11v11h-11z"],
  agent: [
    "M12 3.5l1.9 5.6 5.6 1.9-5.6 1.9L12 18.5l-1.9-5.6L4.5 11l5.6-1.9z",
    "M18.5 16v4",
    "M16.5 18h4",
  ],
  gate: [circle(12, 12, 8.5), "M10 9v6", "M14 9v6"],
  ask: [circle(12, 12, 8.5), "M9.7 9.6a2.4 2.4 0 1 1 3.3 2.2c-.6.3-1 .8-1 1.5v.3", "M12 16.6h.01"],
  parallel: ["M3.5 12h4", "M7.5 12c2.5 0 2-5 5-5h8", "M7.5 12c2.5 0 2 5 5 5h8"],
  commit: [circle(12, 12, 3.5), "M3.5 12h5", "M15.5 12h5"],
  undo: ["M9 14.5 4.5 10 9 5.5", "M4.5 10h10a5 5 0 0 1 0 10H11"],
  redo: ["M15 14.5l4.5-4.5L15 5.5", "M19.5 10h-10a5 5 0 0 0 0 10H13"],
} satisfies Record<string, readonly string[]>;

export type IconName = keyof typeof paths;

/**
 * One of Calin's icons, 16 px unless `class` sizes it. Decorative: the
 * control around it carries the name, so the icon itself is hidden from
 * assistive technology.
 */
export function Icon(props: { name: IconName; class?: string }) {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="1.5"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
      class={["shrink-0", props.class ?? "size-4"]}
    >
      <IconPaths name={props.name} />
    </svg>
  );
}

function IconPaths(props: { name: IconName }) {
  // The stroke is 1.5 px on screen at every size, not 1.5 grid units.
  return (
    <For each={paths[props.name]}>{(d) => <path d={d} vector-effect="non-scaling-stroke" />}</For>
  );
}

/**
 * The same icon inside a drawing that is already SVG (a graph's card): its
 * top-left corner at (`x`, `y`), `size` units wide, in the `color` it inherits.
 */
export function IconGlyph(props: { name: IconName; x: number; y: number; size: number }) {
  return (
    <g
      transform={`translate(${props.x},${props.y}) scale(${props.size / 24})`}
      fill="none"
      stroke="currentColor"
      stroke-width="1.5"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
    >
      <IconPaths name={props.name} />
    </g>
  );
}
