import type { CheckState } from "@calin/client/gen/CheckState";
import { Show } from "solid-js";
import { Chip } from "./Chip";

const LOOK = {
  passing: { mark: "✅", label: "CI passed", color: "var(--c-state-done)" },
  failing: { mark: "❌", label: "CI failed", color: "var(--c-state-error)" },
  pending: { mark: "⏳", label: "CI running", color: "var(--c-state-question)" },
} as const;

/** A pull request's checks in short (README: "✅ CI", "❌ CI", "⏳ CI"); nothing when it has none. */
export function CiTag(props: { state: CheckState }) {
  return (
    <Show when={props.state === "none" ? undefined : LOOK[props.state as keyof typeof LOOK]}>
      {(look) => (
        <span role="img" aria-label={look().label} class="inline-flex">
          <Chip color={look().color}>
            <span aria-hidden="true">{look().mark} CI</span>
          </Chip>
        </span>
      )}
    </Show>
  );
}
