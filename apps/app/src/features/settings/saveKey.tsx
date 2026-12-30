// Ctrl+S (⌘S) in the settings: a press is a click on a Save button of the page (workspace spec,
// section 3). The buttons are found on the page, so each keeps its own rule for being disabled.
import type { JSX } from "@solidjs/web";
import { onSettled } from "solid-js";
import { isSavePress, SAVE_KEYS } from "../../app/keys";
import { Button } from "../../ui/Button";
import { Tooltip } from "../../ui/Tooltip";

/** The Save button of a page or of a form. */
export function SaveButton(props: {
  disabled: boolean;
  onSave: () => void;
  children: JSX.Element;
}) {
  return (
    <Tooltip text={`Save · ${SAVE_KEYS}`} placement="above">
      <Button
        variant="primary"
        save
        shortcut={SAVE_KEYS}
        disabled={props.disabled}
        onClick={() => props.onSave()}
      >
        {props.children}
      </Button>
    </Tooltip>
  );
}

/** A form with a Save button of its own: Ctrl+S in it is for that button. */
export function SaveForm(props: { class?: string; children: JSX.Element }) {
  return (
    <div data-save-form="" class={props.class}>
      {props.children}
    </div>
  );
}

const SAVE = "button[data-save]";
const FORM = "[data-save-form]";

/** The button a press is for: the one of the form that has the focus, else the page's own. */
function saveButton(): HTMLButtonElement | undefined {
  const form = document.activeElement?.closest(FORM);
  if (form) return form.querySelector<HTMLButtonElement>(SAVE) ?? undefined;
  return [...document.querySelectorAll<HTMLButtonElement>(SAVE)].find(
    (button) => button.closest(FORM) === null,
  );
}

/** Makes Ctrl+S save for as long as the settings are on screen. */
export function useSaveKey(): void {
  onSettled(() => {
    const onKey = (event: KeyboardEvent) => {
      if (!isSavePress(event)) return;
      event.preventDefault();
      const behindDialog = document.querySelector('[aria-modal="true"]') !== null;
      if (!event.repeat && !behindDialog) saveButton()?.click();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  });
}
