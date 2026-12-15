import type { JSX } from "@solidjs/web";
import { onSettled, Show } from "solid-js";
import { Floating } from "./Floating";
import type { Placement } from "./place";

export type PopoverProps = {
  open: boolean;
  /** The element it opens from. */
  anchor?: HTMLElement;
  /** right: beside the anchor, tops aligned (a task row's card). below: under it. above: over it. */
  placement?: Placement;
  /** What the card is about, for screen readers. */
  label: string;
  /** Escape, or a press outside the card and its anchor. */
  onClose: () => void;
  /** The pointer is on the card or leaves it: a card opened by hover stays while it is on it. */
  onPointerEnter?: () => void;
  onPointerLeave?: () => void;
  children: JSX.Element;
};

function Card(props: PopoverProps & { anchor: HTMLElement }) {
  let card: HTMLDivElement | undefined;
  onSettled(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") props.onClose();
    };
    const onPress = (event: PointerEvent) => {
      const target = event.target as Node | null;
      if (card?.contains(target) || props.anchor.contains(target)) return;
      props.onClose();
    };
    document.addEventListener("keydown", onKey);
    document.addEventListener("pointerdown", onPress);
    return () => {
      document.removeEventListener("keydown", onKey);
      document.removeEventListener("pointerdown", onPress);
    };
  });
  return (
    <Floating
      anchor={props.anchor}
      placement={props.placement ?? "below"}
      role="dialog"
      label={props.label}
      ref={(element) => (card = element)}
      onPointerEnter={props.onPointerEnter}
      onPointerLeave={props.onPointerLeave}
      class="flex w-84 max-w-[calc(100vw-16px)] flex-col gap-2 rounded-box border border-line bg-raised p-3 text-label shadow-raised"
    >
      {props.children}
    </Floating>
  );
}

/** A card over the page next to its anchor, that closes on Escape or a press elsewhere. */
export function Popover(props: PopoverProps) {
  return (
    <Show when={props.open ? props.anchor : undefined}>
      {(anchor) => <Card {...props} anchor={anchor()} />}
    </Show>
  );
}
