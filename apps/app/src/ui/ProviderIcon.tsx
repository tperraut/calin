import { Show } from "solid-js";
import { Icon } from "./Icon";
import { RUNNER_BRANDS } from "./icons";

/**
 * A runner's mark: its brand (Claude, OpenAI for Codex) or, for a runner with none, its initial
 * in a small circle. Decoration: the text beside it names the runner.
 */
export function ProviderIcon(props: { runner: string; size?: number }) {
  const size = () => props.size ?? 16;
  const brand = () => RUNNER_BRANDS[props.runner];
  return (
    <Show
      when={brand()}
      fallback={
        <svg
          viewBox="0 0 16 16"
          width={size()}
          height={size()}
          class="flex-none"
          aria-hidden="true"
          data-icon="runner-letter"
        >
          <circle cx="8" cy="8" r="7" fill="none" stroke="currentColor" stroke-width="1.5" />
          <text
            x="8"
            y="8"
            text-anchor="middle"
            dominant-baseline="central"
            font-size="9"
            font-weight="600"
            fill="currentColor"
          >
            {props.runner.charAt(0).toUpperCase()}
          </text>
        </svg>
      }
    >
      {(name) => <Icon name={name()} size={size()} />}
    </Show>
  );
}
