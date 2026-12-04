import { ariaBool } from "./aria";
import type { JSX } from "@solidjs/web";

export type ButtonProps = {
  variant?: "default" | "primary";
  /** One choice of several that is the current one. */
  selected?: boolean;
  size?: "normal" | "small";
  type?: "button" | "submit";
  disabled?: boolean;
  onClick?: (event: MouseEvent) => void;
  class?: string;
  children: JSX.Element;
};

/** A text button: outlined, or filled with the accent for the one main action of a screen. */
export function Button(props: ButtonProps) {
  return (
    <button
      type={props.type ?? "button"}
      disabled={props.disabled}
      aria-pressed={props.selected === undefined ? undefined : ariaBool(props.selected)}
      onClick={(event) => props.onClick?.(event)}
      class={[
        "inline-flex min-h-11 items-center justify-center gap-2 whitespace-nowrap rounded-box border desk:min-h-0",
        props.size === "small"
          ? "px-3 py-2 text-button-small desk:px-2 desk:py-0"
          : "px-4 py-3 text-button desk:px-3 desk:py-1",
        props.variant === "primary"
          ? "border-accent bg-accent font-semibold text-on-accent"
          : props.selected === true
            ? "border-accent bg-accent-soft text-accent"
            : "border-line hover:bg-selected",
        "disabled:border-raised disabled:bg-transparent disabled:font-normal disabled:text-disabled",
        props.class,
      ]}
    >
      {props.children}
    </button>
  );
}
