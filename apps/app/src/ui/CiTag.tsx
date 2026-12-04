import type { CheckState } from "@calin/client/gen/CheckState";
import { Show } from "solid-js";
import { Chip } from "./Chip";

const LOOK = {
  passing: { mark: "✅", label: "CI passed", color: "var(--c-state-done)" },
  failing: { mark: "❌", label: "CI failed", color: "var(--c-state-error)" },
  pending: { mark: "⏳", label: "CI running", color: "var(--c-state-question)" },
} as const;

export type CiTagProps = {
  state: CheckState;
  /** The mark alone, with `note` after it (a table cell), instead of the "✅ CI" chip. */
  compact?: boolean;
  /** Compact only: the failing check's name. */
  note?: string;
};

/** A pull request's checks in short (README: "✅ CI", "❌ CI", "⏳ CI"); nothing when it has none. */
export function CiTag(props: CiTagProps) {
  return (
    <Show when={props.state === "none" ? undefined : LOOK[props.state as keyof typeof LOOK]}>
      {(look) => (
        <Show
          when={props.compact === true}
          fallback={
            <span role="img" aria-label={look().label} class="inline-flex">
              <Chip color={look().color}>
                <span aria-hidden="true">{look().mark} CI</span>
              </Chip>
            </span>
          }
        >
          <span
            role="img"
            aria-label={props.note === undefined ? look().label : `${look().label}: ${props.note}`}
            class="inline-flex items-center gap-1 text-small"
            style={{ color: look().color }}
          >
            <span aria-hidden="true">{look().mark}</span>
            <Show when={props.note}>
              <span aria-hidden="true">{props.note}</span>
            </Show>
          </span>
        </Show>
      )}
    </Show>
  );
}
