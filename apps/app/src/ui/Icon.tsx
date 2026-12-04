import { iconDrawing, type IconName } from "./icons";

export type IconProps = {
  name: IconName;
  /** Width and height in px; 16 by default. */
  size?: number;
  /** Given, the icon is an image with this name; else it is decoration beside a text or a label. */
  label?: string;
  /** Draw a brand mark in the text colour, not its own (a disabled button). */
  muted?: boolean;
  class?: string;
};

/** One icon of the app's set (icons.ts), in the current text colour unless it is a brand mark. */
export function Icon(props: IconProps) {
  const drawing = () => iconDrawing(props.name);
  return (
    <svg
      class={["flex-none", props.class]}
      width={props.size ?? 16}
      height={props.size ?? 16}
      viewBox={drawing().viewBox}
      fill={props.muted === true ? "currentColor" : (drawing().fill ?? "currentColor")}
      role={props.label === undefined ? undefined : "img"}
      aria-label={props.label}
      aria-hidden={props.label === undefined ? "true" : undefined}
      data-icon={props.name}
    >
      <path d={drawing().d} />
    </svg>
  );
}
