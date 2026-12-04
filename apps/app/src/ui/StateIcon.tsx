import { Chip } from "./Chip";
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

/** A task's state as a chip: the same icon, word and colour as everywhere else. */
export function StateTag(props: { state: TaskState }) {
  return (
    <span class="inline-flex" data-task-state={props.state}>
      <Chip color={STATE_LOOK[props.state].color}>
        <Icon name={props.state} size={14} />
        {STATE_LOOK[props.state].label}
      </Chip>
    </span>
  );
}
