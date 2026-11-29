import { isCommandKey } from "../state/shortcuts";

/** The chord that submits a multi-line field: the `send` command's (Ctrl+Enter, or Cmd+Enter on a Mac, unless rebound). */
const isSubmitChord = (event: KeyboardEvent): boolean => isCommandKey(event, "send");

/** A form's submit handler: the page stays where it is and `send` does the work. */
export const onFormSubmit =
  (send: () => Promise<void>) =>
  (event: Event): void => {
    event.preventDefault();
    void send();
  };

/** A multi-line field's key handler: the submit chord sends, every other key types. */
export const onSubmitChord =
  (send: () => Promise<void>) =>
  (event: KeyboardEvent): void => {
    if (!isSubmitChord(event)) return;
    event.preventDefault();
    void send();
  };
