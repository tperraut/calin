import { For } from "solid-js";
import { ariaBool } from "./aria";

/**
 * One choice of a few, drawn as joined segments with the current one filled: a way to look at
 * the same data differently, as opposed to `Choice` (separate buttons) and `Chip` (a value that
 * is kept or not). On a narrow screen the segments wrap and share each line.
 */
export function Segmented<T extends string>(props: {
  label: string;
  options: readonly { value: T; label: string }[];
  value: T;
  onChange: (value: T) => void;
}) {
  return (
    <div
      role="group"
      aria-label={props.label}
      class="flex w-full flex-wrap gap-1 rounded-box border border-line bg-panel p-1 desk:inline-flex desk:w-auto"
    >
      <For each={props.options}>
        {(option) => (
          <button
            type="button"
            aria-pressed={ariaBool(props.value === option.value)}
            onClick={() => props.onChange(option.value)}
            class={[
              "min-h-11 min-w-fit flex-1 cursor-pointer rounded-small px-3 text-button desk:min-h-0 desk:flex-none desk:py-1",
              props.value === option.value
                ? "bg-accent font-semibold text-on-accent"
                : "text-muted hover:bg-selected hover:text-text",
            ]}
          >
            {option.label}
          </button>
        )}
      </For>
    </div>
  );
}
