import { STATE_LOOK } from "./states";

/** From this share on, a ring turns to the question colour: the limit is close. */
export const RING_WARN = 0.8;

/** A ring's colour: the error colour when refused, question from 80%, the accent otherwise. */
export function ringColor(used: number, refused = false): string {
  if (refused) return STATE_LOOK.error.color;
  return used >= RING_WARN ? STATE_LOOK.question.color : "var(--c-accent)";
}

const RADIUS = 11;
const CIRCUMFERENCE = 2 * Math.PI * RADIUS;

/**
 * A share from 0 to 1 as a ring with its percentage inside, without the % sign so that three
 * digits still fit. `label` names it for screen readers.
 */
export function ProgressRing(props: {
  value: number;
  label: string;
  refused?: boolean;
  size?: number;
}) {
  const share = () => Math.min(1, Math.max(0, props.value));
  return (
    <svg
      role="img"
      aria-label={props.label}
      viewBox="0 0 28 28"
      width={props.size ?? 28}
      height={props.size ?? 28}
      class="flex-none"
    >
      <circle cx="14" cy="14" r={RADIUS} fill="none" stroke="var(--c-border)" stroke-width="3" />
      <circle
        cx="14"
        cy="14"
        r={RADIUS}
        fill="none"
        stroke={ringColor(props.value, props.refused)}
        stroke-width="3"
        stroke-linecap="round"
        stroke-dasharray={`${share() * CIRCUMFERENCE} ${CIRCUMFERENCE}`}
        transform="rotate(-90 14 14)"
      />
      <text
        x="14"
        y="14"
        text-anchor="middle"
        dominant-baseline="central"
        font-size="9"
        font-weight="600"
        fill="var(--c-text)"
      >
        {Math.round(share() * 100)}
      </text>
    </svg>
  );
}
