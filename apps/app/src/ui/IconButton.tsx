import { ariaBool } from "./aria";
import type { JSX } from "@solidjs/web";
import { Show } from "solid-js";
import { Icon } from "./Icon";
import type { IconName } from "./icons";
import { Tooltip } from "./Tooltip";

export type IconButtonProps = {
  icon: IconName;
  /** What the button does: its accessible name and its tooltip. */
  label: string;
  /** Shown after the label in the tooltip, as written there: "ALT N". */
  shortcut?: string;
  /** A tooltip other than "label · shortcut", when the label alone says too little. */
  tooltip?: string;
  /**
   * plain: icon only (status bar, rows). boxed: outlined (editors).
   * large: outlined with more room (composer). primary: filled with the accent (Send, New task).
   */
  variant?: "plain" | "boxed" | "large" | "primary";
  /** A link to an address of the app instead of an action. */
  href?: string;
  /** With `href`: a link out of the app, opened in a new tab. */
  external?: boolean;
  onClick?: (event: MouseEvent) => void;
  disabled?: boolean;
  /** A toggle that is on (a pinned task): accent colour, and `aria-pressed`. */
  pressed?: boolean;
  /** An action is running: the icon spins (not under reduced motion) and the button says it is busy. */
  busy?: boolean;
  /** Icon size in px; 16 by default. */
  size?: number;
  tooltipPlacement?: "below" | "above";
  class?: string;
  /** After the icon: a count. */
  children?: JSX.Element;
};

/** A modifier as a tooltip prints it → its name in `aria-keyshortcuts`. */
const KEY_NAMES: Record<string, string> = {
  CTRL: "Control",
  ALT: "Alt",
  ENTER: "Enter",
  "⌘": "Meta",
  "⌥": "Alt",
};

/** A shortcut as a tooltip prints it ("CTRL K") → the value of `aria-keyshortcuts` ("Control+K"). */
export const ariaKeys = (shortcut: string | undefined): string | undefined =>
  shortcut
    ?.split(" ")
    .map((key) => KEY_NAMES[key] ?? key)
    .join("+");

const VARIANT = {
  plain: "rounded-small p-1 text-muted hover:bg-selected hover:text-text",
  boxed: "rounded-small border border-line p-1 text-text hover:bg-selected desk:min-w-6",
  large: "rounded-box border border-line p-2 text-muted hover:bg-selected hover:text-text",
  primary: "rounded-box border border-accent bg-accent p-2 text-on-accent",
} as const;

/**
 * A button that shows an icon, always with a tooltip (Tooltip.tsx) and an accessible name.
 * At least 44 px square on a phone; as small as its padding allows on a desk.
 */
export function IconButton(props: IconButtonProps) {
  const tip = () =>
    props.tooltip ??
    (props.shortcut === undefined ? props.label : `${props.label} · ${props.shortcut}`);
  const classes = () => [
    "relative inline-flex min-h-11 min-w-11 flex-none items-center justify-center gap-1 select-none text-small [-webkit-touch-callout:none] desk:min-h-0 desk:min-w-0",
    VARIANT[props.variant ?? "plain"],
    { "text-accent hover:text-accent": props.pressed === true },
    {
      "cursor-default text-disabled hover:bg-transparent hover:text-disabled":
        props.disabled === true,
    },
    props.class,
  ];
  // `aria-keyshortcuts` wants the standard key names, whatever the tooltip prints for this platform.
  const keys = () => ariaKeys(props.shortcut);
  const content = () => (
    <>
      <Icon
        name={props.icon}
        size={props.size ?? 16}
        muted={props.disabled === true}
        class={props.busy === true ? "animate-spin motion-reduce:animate-none" : undefined}
      />
      {props.children}
    </>
  );
  return (
    <Tooltip text={tip()} placement={props.tooltipPlacement}>
      <Show
        when={props.href !== undefined && props.disabled !== true}
        fallback={
          <button
            type="button"
            class={classes()}
            aria-label={props.label}
            aria-keyshortcuts={keys()}
            aria-pressed={props.pressed === undefined ? undefined : ariaBool(props.pressed)}
            // Not the native attribute: a disabled control gets no pointer events, so no tooltip.
            aria-disabled={props.disabled === true ? "true" : undefined}
            aria-busy={props.busy === true ? "true" : undefined}
            onClick={(event) => {
              if (props.disabled !== true) props.onClick?.(event);
            }}
          >
            {content()}
          </button>
        }
      >
        <a
          href={props.href}
          target={props.external === true ? "_blank" : undefined}
          rel={props.external === true ? "noopener noreferrer" : undefined}
          class={classes()}
          aria-label={props.label}
          aria-keyshortcuts={keys()}
        >
          {content()}
        </a>
      </Show>
    </Tooltip>
  );
}
