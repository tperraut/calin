import { Portal } from "@solidjs/web";
import type { JSX } from "@solidjs/web";
import { onSettled, Show } from "solid-js";
import { Button } from "./Button";

export type DialogProps = {
  open: boolean;
  /** What the dialog asks or shows, for screen readers. */
  label: string;
  /** Escape, or a press on the dimmed page around the card. */
  onClose: () => void;
  /** On a phone the card fills the screen, with no margin, border or corners. */
  fill?: boolean;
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
        class={[
          "fixed inset-0 z-40 flex items-center justify-center bg-scrim",
          props.fill === true ? "desk:p-4" : "p-4",
        ]}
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
            "flex max-h-full w-full max-w-lg flex-col gap-3 overflow-y-auto border-line bg-card p-4 shadow-raised",
            props.fill === true
              ? "rounded-none desk:rounded-box desk:border"
              : "rounded-box border",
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

export type ConfirmDialogProps = {
  open: boolean;
  /** The question, as the heading and the dialog's accessible name: "Stop this task?". */
  title: string;
  /** The button that does it: "Stop the task". */
  confirm: string;
  /** While the action runs: both buttons wait, and Escape does not close. */
  busy?: boolean;
  /** Why the action failed, under the text. */
  problem?: string;
  onConfirm: () => void;
  onClose: () => void;
  /** What happens, and what stays. */
  children: JSX.Element;
};

/** Asks before an action that cannot be undone: what it does, then Cancel or the action. */
export function ConfirmDialog(props: ConfirmDialogProps) {
  return (
    <Dialog
      open={props.open}
      label={props.title}
      onClose={() => {
        if (props.busy !== true) props.onClose();
      }}
    >
      <h2 class="m-0 text-title font-semibold">{props.title}</h2>
      {props.children}
      <Show when={props.problem}>
        {(text) => (
          <p role="alert" class="m-0 text-small whitespace-pre-line text-error">
            {text()}
          </p>
        )}
      </Show>
      <div class="flex flex-wrap justify-end gap-2">
        <Button disabled={props.busy} onClick={() => props.onClose()}>
          Cancel
        </Button>
        <Button variant="primary" disabled={props.busy} onClick={() => props.onConfirm()}>
          {props.confirm}
        </Button>
      </div>
    </Dialog>
  );
}
