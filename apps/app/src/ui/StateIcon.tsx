import { Icon } from "./Icon";
import { STATE_LOOK, type TaskState } from "./states";

/** A task's state as an icon in its colour, named for screen readers. */
export function StateIcon(props: { state: TaskState; size?: number; class?: string }) {
  return (
    <span
      class={["inline-flex flex-none", props.class]}
      style={{ color: STATE_LOOK[props.state].color }}
    >
      <Icon name={props.state} size={props.size ?? 16} label={STATE_LOOK[props.state].label} />
    </span>
  );
}

/** A task's state as its word in its colour. */
export function StateLabel(props: { state: TaskState; class?: string }) {
  return (
    <span class={props.class} style={{ color: STATE_LOOK[props.state].color }}>
      {STATE_LOOK[props.state].label}
    </span>
  );
}
