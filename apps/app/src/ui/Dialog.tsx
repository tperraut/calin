import { Portal } from "@solidjs/web";
import type { JSX } from "@solidjs/web";
import { onSettled, Show } from "solid-js";

export type DialogProps = {
  open: boolean;
  /** What the dialog asks or shows, for screen readers. */
  label: string;
  /** Escape, or a press on the dimmed page around the card. */
  onClose: () => void;
  class?: string;
  children: JSX.Element;
};

const FOCUSABLE =
  'button:not([disabled]), [href], input:not([disabled]), select, textarea, [tabindex]:not([tabindex="-1"])';

function Overlay(props: DialogProps) {
  let card: HTMLDivElement | undefined;
  onSettled(() => {
    const before = document.activeElement as HTMLElement | null;
    (card?.querySelector<HTMLElement>(FOCUSABLE) ?? card)?.focus();
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") props.onClose();
    };
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("keydown", onKey);
      before?.focus();
    };
  });
  return (
    <Portal>
      <div
        class="fixed inset-0 z-40 flex items-center justify-center bg-scrim p-4"
        onClick={(event) => {
          if (event.target === event.currentTarget) props.onClose();
        }}
      >
        <div
          ref={(element) => (card = element)}
          role="dialog"
          aria-modal="true"
          aria-label={props.label}
          tabindex={-1}
          class={[
            "flex max-h-full w-full max-w-lg flex-col gap-3 overflow-y-auto rounded-box border border-line bg-card p-4 shadow-raised",
            props.class,
          ]}
        >
          {props.children}
        </div>
      </div>
    </Portal>
  );
}

/** A card in front of the dimmed page; it takes the focus and gives it back when it closes. */
export function Dialog(props: DialogProps) {
  return (
    <Show when={props.open}>
      <Overlay {...props} />
    </Show>
  );
}
