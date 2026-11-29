import { createEffect, createSignal, createUniqueId, onSettled, Show, type Setter } from "solid-js";
import { onCommand, titleWithKey } from "../state/shortcuts";
import { AttachmentTray, NO_UPLOADS, type Uploads } from "../lib/attachments";
import { createRequest } from "../lib/request";
import { onFormSubmit, onSubmitChord } from "../lib/submit";
import { AttachButton, dropTarget, PickedChips } from "./Attachments";
import { ErrorNote } from "./ErrorNote";

type Prefill = { text: string; seq: number };

type MessageBoxProps = {
  enabled: boolean;
  closedHint: string;
  resumes?: boolean;
  /** `seq` tells apart two requests for the same text. */
  prefill?: Prefill;
  /** False while another panel covers the box; taken as true when absent. */
  shown?: boolean;
  /** Where files picked to send are staged; without it nothing can be attached. */
  uploads?: Uploads;
  /** `attachments` are the ids of the staged files that go with the text. */
  onSend: (text: string, attachments: string[]) => Promise<void>;
};

/** Two lines as a rule; a longer draft (one written for the reader, say) shows more of itself. */
function draftRows(draft: string): number {
  const lines = draft.split("\n").length;
  return lines <= 2 ? 2 : Math.min(6, lines + 2);
}

function placeholder(props: MessageBoxProps): string {
  if (!props.enabled) return props.closedHint;
  return props.resumes === true ? "Message the agent to continue" : "Message the agent";
}

const verb = (props: MessageBoxProps): string => (props.resumes === true ? "Continue" : "Send");

/**
 * Puts each prefill in the draft once, and moves the focus to the field.
 * A box behind another panel cannot take the focus: it is given once the box shows.
 */
function followPrefill(
  props: MessageBoxProps,
  setDraft: Setter<string>,
  field: () => HTMLTextAreaElement | undefined,
): void {
  let applied = 0;
  let focusOwed = false;
  createEffect(
    () => ({ prefill: props.prefill, shown: props.shown !== false }),
    ({ prefill, shown }) => {
      if (prefill && prefill.seq !== applied) {
        applied = prefill.seq;
        focusOwed = true;
        setDraft(prefill.text);
      }
      const target = field();
      if (!focusOwed || !shown || !target) return;
      focusOwed = false;
      target.focus();
    },
  );
}

/**
 * The box that sends text to a session's lead agent. When `enabled` is false
 * the field shows `closedHint` instead of accepting input. With `resumes`, the
 * message restarts a stopped or failed agent, and the button says so.
 *
 * `prefill` replaces the draft with a text written elsewhere on the page and
 * moves the focus to it, as soon as the box is on screen; the reader sends it.
 */
export function MessageBox(props: MessageBoxProps) {
  const [draft, setDraft] = createSignal("");
  const fieldId = createUniqueId();
  const errorId = createUniqueId();
  let field: HTMLTextAreaElement | undefined;
  followPrefill(props, setDraft, () => field);
  onSettled(() => onCommand("focus-message", () => field?.focus()));
  const tray = new AttachmentTray(props.uploads ?? NO_UPLOADS);
  const drop = dropTarget(tray, () => props.enabled && props.uploads !== undefined);

  const sending = createRequest(async () => {
    await props.onSend(draft().trim(), tray.ids());
    setDraft("");
    tray.sent();
  });
  // A message may be files alone; never while one is still on its way.
  const empty = () => draft().trim() === "" && tray.ids().length === 0;
  async function submit(): Promise<void> {
    if (empty() || tray.uploading() || !props.enabled) return;
    await sending.run();
  }

  return (
    <form
      class={[
        "flex flex-col gap-1.5 border-t border-line bg-surface p-3",
        drop.over() && "outline-2 -outline-offset-2 outline-accent",
      ]}
      onSubmit={onFormSubmit(submit)}
      {...drop.handlers}
    >
      <ErrorNote message={sending.error()} id={errorId} />
      <PickedChips tray={tray} />
      <div class="flex items-end gap-2">
        <Show when={props.uploads}>
          <AttachButton tray={tray} disabled={!props.enabled} />
        </Show>
        <label for={fieldId} class="sr-only">
          Message to the agent
        </label>
        <textarea
          id={fieldId}
          ref={(element) => (field = element)}
          class="field min-h-11 flex-1 resize-none px-3 py-2"
          rows={draftRows(draft())}
          placeholder={placeholder(props)}
          title={titleWithKey("Message to the agent", "focus-message")}
          value={draft()}
          disabled={!props.enabled}
          aria-describedby={sending.error() === undefined ? undefined : errorId}
          onInput={(event) => setDraft(event.currentTarget.value)}
          onKeyDown={onSubmitChord(submit)}
        />
        <button
          type="submit"
          class="btn btn-primary"
          title={titleWithKey(verb(props), "send")}
          disabled={!props.enabled || sending.busy() || tray.uploading()}
        >
          {sending.busy() ? "Sending…" : verb(props)}
        </button>
      </div>
    </form>
  );
}
