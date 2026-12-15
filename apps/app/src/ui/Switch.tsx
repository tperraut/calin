import { ariaBool } from "./aria";

/** An on/off switch for a thing that takes effect at once. At least 44 px square on a phone. */
export function Switch(props: {
  /** Its accessible name, for both states: "Switch Nightly on". */
  label: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
  disabled?: boolean;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={ariaBool(props.checked)}
      aria-label={props.label}
      disabled={props.disabled}
      onClick={() => props.onChange(!props.checked)}
      class="inline-flex min-h-11 min-w-11 flex-none items-center justify-center desk:min-h-0 desk:min-w-0"
    >
      <span
        aria-hidden="true"
        class={[
          "flex h-6 w-10 items-center rounded-chip",
          props.checked ? "bg-accent" : "bg-raised",
        ]}
      >
        <span
          class={[
            "ml-1 size-4 rounded-chip transition-transform motion-reduce:transition-none",
            props.checked ? "translate-x-4 bg-on-accent" : "bg-muted",
          ]}
        />
      </span>
    </button>
  );
}
