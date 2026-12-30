import { ariaBool } from "./aria";
import type { JSX } from "@solidjs/web";
import { Show } from "solid-js";
import { ariaKeys } from "./keyNames";

export type ButtonProps = {
  variant?: "default" | "primary";
  /** One choice of several that is the current one. */
  selected?: boolean;
  /** With `selected`: the button is one radio of a `radiogroup`, and `selected` is its checked state. */
  radio?: boolean;
  /** `github`: GitHub's own dark-theme buttons (green primary, grey default), for the previews. */
  look?: "github";
  size?: "normal" | "small";
  type?: "button" | "submit";
  disabled?: boolean;
  /** A link to an address of the app instead of an action. */
  href?: string;
  /** With `href`: a link out of the app, opened in a new tab. */
  external?: boolean;
  onClick?: (event: MouseEvent) => void;
  /** Its keys as a tooltip writes them ("CTRL S"), for `aria-keyshortcuts`. */
  shortcut?: string;
  /** The button Ctrl+S clicks in the settings (settings/saveKey.tsx). */
  save?: boolean;
  /**
   * The text is free (an agent's or a user's words, of any length): it wraps inside the
   * button, which never grows past its container. A fixed label stays on one line.
   */
  wrap?: boolean;
  /** The accessible name, when the text alone says too little. It holds the text. */
  label?: string;
  class?: string;
  children: JSX.Element;
};

const PRIMARY = "border-accent bg-accent font-semibold text-on-accent hover:text-on-accent";
const DISABLED =
  "disabled:border-raised disabled:bg-transparent disabled:font-normal disabled:text-disabled";

/** A text button: outlined, or filled with the accent for the one main action of a screen. */
export function Button(props: ButtonProps) {
  const classes = () => [
    "inline-flex min-h-11 items-center gap-2 rounded-box border desk:min-h-0",
    props.wrap === true
      ? "max-w-full justify-start break-words text-left"
      : "justify-center whitespace-nowrap",
    props.size === "small"
      ? "px-3 py-2 text-button-small desk:px-2 desk:py-0"
      : "px-4 py-3 text-button desk:px-3 desk:py-1",
    colours(),
    props.class,
  ];
  const colours = () => {
    const github = props.look === "github";
    if (props.variant === "primary") {
      return github
        ? "border-gh-button-primary bg-gh-button-primary font-semibold text-gh-button-primary-text hover:bg-gh-button-primary-hover hover:text-gh-button-primary-text disabled:opacity-60"
        : `${PRIMARY} ${DISABLED}`;
    }
    if (props.selected === true) {
      return github
        ? "border-accent bg-accent-soft text-accent disabled:opacity-60"
        : `border-accent bg-accent-soft text-accent ${DISABLED}`;
    }
    return github
      ? "border-gh-button-border bg-gh-button text-gh-button-text hover:bg-gh-button-hover hover:text-gh-button-text disabled:opacity-60"
      : `border-line text-text hover:bg-selected hover:text-text ${DISABLED}`;
  };
  return (
    <Show
      when={props.href !== undefined && props.disabled !== true}
      fallback={
        <button
          type={props.type ?? "button"}
          disabled={props.disabled}
          aria-label={props.label}
          aria-keyshortcuts={ariaKeys(props.shortcut)}
          data-save={props.save === true ? "" : undefined}
          role={props.radio === true ? "radio" : undefined}
          aria-checked={
            props.radio === true && props.selected !== undefined
              ? ariaBool(props.selected)
              : undefined
          }
          aria-pressed={
            props.selected === undefined || props.radio === true
              ? undefined
              : ariaBool(props.selected)
          }
          onClick={(event) => props.onClick?.(event)}
          class={classes()}
        >
          {props.children}
        </button>
      }
    >
      <a
        href={props.href}
        aria-label={props.label}
        target={props.external === true ? "_blank" : undefined}
        rel={props.external === true ? "noopener noreferrer" : undefined}
        class={classes()}
        aria-current={props.selected === true ? "page" : undefined}
      >
        {props.children}
      </a>
    </Show>
  );
}
