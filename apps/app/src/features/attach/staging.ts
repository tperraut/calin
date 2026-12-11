import type { Attachment } from "@calin/client/gen/Attachment";
import { createSignal, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";

/** One file the user picked: going up, staged on the server, or refused. */
export type Staged = {
  key: number;
  name: string;
  size: number;
  state: "uploading" | "ready" | "failed";
  /** The staged upload, once the server accepted it. */
  attachment?: Attachment;
  /** Why the server refused it. */
  error?: string;
};

/**
 * The files staged for the next message (workspace spec, section 1), for any box that sends one:
 * the new-task page and a task's message box. Each file goes up the moment it is picked
 * (`POST /attachments`); removing one forgets it on the server. The ids go in the message's
 * `attachments` and the files are cleared once it is sent. The server judges each file; this
 * keeps its words for the chip.
 *
 * The list lives with the box, not with a draft: leaving the page drops it (the server sweeps
 * what was staged within a day), unlike the typed text.
 */
export function createStaging() {
  const { api } = useContext(AppDataContext);
  const [items, setItems] = createSignal<readonly Staged[]>([]);
  const [dragging, setDragging] = createSignal(false);
  let next = 0;
  // The list as a plain value, for the callbacks (an upload that ends, a discard) that are not
  // a place to read a signal.
  let latest: readonly Staged[] = [];
  const update = (change: (known: readonly Staged[]) => readonly Staged[]) => {
    latest = change(latest);
    setItems(latest);
  };

  const patch = (key: number, change: Partial<Staged>) =>
    update((known) => known.map((one) => (one.key === key ? { ...one, ...change } : one)));
  const forget = (id: string) => api.forgetAttachment(id).catch(() => undefined);

  const add = (list: FileList | readonly File[] | null | undefined): void => {
    for (const file of Array.from(list ?? [])) {
      const key = next++;
      update((known) => [...known, { key, name: file.name, size: file.size, state: "uploading" }]);
      api.uploadAttachment(file.name, file).then(
        (attachment) => {
          // Removed while it was going up: the server still holds it.
          if (!latest.some((one) => one.key === key)) void forget(attachment.id);
          else patch(key, { state: "ready", attachment, size: attachment.size });
        },
        (error: unknown) => patch(key, { state: "failed", error: messageOf(error) }),
      );
    }
  };
  const remove = (one: Staged) => {
    update((known) => known.filter((other) => other.key !== one.key));
    if (one.attachment !== undefined) void forget(one.attachment.id);
  };

  return {
    items,
    dragging,
    add,
    remove,
    /** The ids of the files the server holds, in the order picked. */
    ids: (): string[] => items().flatMap((one) => (one.attachment ? [one.attachment.id] : [])),
    /** Some file is still going up: sending now would leave it out. */
    uploading: (): boolean => items().some((one) => one.state === "uploading"),
    /** Forgets every staged file on the server: the box is for another conversation now. */
    discard: (): void => {
      for (const one of latest) if (one.attachment !== undefined) void forget(one.attachment.id);
      update(() => []);
    },
    /** After a send: the server has taken the files, so there is nothing to forget. */
    clear: (): void => update(() => []),
    /** Files the server staged again (a queued message taken back): ready to send at once. */
    restore: (attachments: readonly Attachment[]): void => {
      for (const attachment of attachments) {
        const key = next++;
        const staged: Staged = {
          key,
          name: attachment.name,
          size: attachment.size,
          state: "ready",
          attachment,
        };
        update((known) => [...known, staged]);
      }
    },
    /** Spread on the box that takes drops. */
    drop: {
      onDragOver: (event: DragEvent) => {
        event.preventDefault();
        setDragging(true);
      },
      onDragLeave: () => setDragging(false),
      onDrop: (event: DragEvent) => {
        event.preventDefault();
        setDragging(false);
        add(event.dataTransfer?.files);
      },
    },
    /** For the text field: an image or file on the clipboard is staged, text pastes as usual. */
    onPaste: (event: ClipboardEvent) => {
      const pasted = event.clipboardData?.files;
      if (pasted === undefined || pasted.length === 0) return;
      event.preventDefault();
      add(pasted);
    },
  };
}

export type Staging = ReturnType<typeof createStaging>;
