import { ariaBool } from "./aria";
import type { JSX } from "@solidjs/web";
import { Show } from "solid-js";

export type ButtonProps = {
  variant?: "default" | "primary";
  /** One choice of several that is the current one. */
  selected?: boolean;
  size?: "normal" | "small";
  type?: "button" | "submit";
  disabled?: boolean;
  /** A link to an address of the app instead of an action. */
  href?: string;
  /** With `href`: a link out of the app, opened in a new tab. */
  external?: boolean;
  onClick?: (event: MouseEvent) => void;
  /**
   * The text is free (an agent's or a user's words, of any length): it wraps inside the
   * button, which never grows past its container. A fixed label stays on one line.
   */
  wrap?: boolean;
  class?: string;
  children: JSX.Element;
};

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
    props.variant === "primary"
      ? "border-accent bg-accent font-semibold text-on-accent hover:text-on-accent"
      : props.selected === true
        ? "border-accent bg-accent-soft text-accent"
        : "border-line text-text hover:bg-selected hover:text-text",
    "disabled:border-raised disabled:bg-transparent disabled:font-normal disabled:text-disabled",
    props.class,
  ];
  return (
    <Show
      when={props.href !== undefined && props.disabled !== true}
      fallback={
        <button
          type={props.type ?? "button"}
          disabled={props.disabled}
          aria-pressed={props.selected === undefined ? undefined : ariaBool(props.selected)}
          onClick={(event) => props.onClick?.(event)}
          class={classes()}
        >
          {props.children}
        </button>
      }
    >
      <a
        href={props.href}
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
