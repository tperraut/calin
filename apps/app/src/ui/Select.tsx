import type { JSX } from "@solidjs/web";
import { Icon } from "./Icon";

/** A native dropdown. Its arrow is drawn here: a browser's own ignores the padding. */
export function Select(props: {
  label: string;
  onChange: (value: string) => void;
  onFocus?: () => void;
  disabled?: boolean;
  /** Its place, height and text size. */
  class?: string;
  children: JSX.Element;
}) {
  return (
    <span class={["relative flex min-h-11 min-w-0", props.class]}>
      <select
        aria-label={props.label}
        disabled={props.disabled}
        class="w-full min-w-0 cursor-pointer appearance-none truncate rounded-box border border-line bg-panel pr-9 pl-3 text-text disabled:cursor-default disabled:text-disabled"
        onFocus={() => props.onFocus?.()}
        onChange={(event) => props.onChange(event.currentTarget.value)}
      >
        {props.children}
      </select>
      <Icon
        name="unfolded"
        size={20}
        class={[
          "pointer-events-none absolute top-1/2 right-2 -translate-y-1/2",
          props.disabled === true ? "text-disabled" : "text-muted",
        ].join(" ")}
      />
    </span>
  );
}
