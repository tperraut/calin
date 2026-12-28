import type { Attachment } from "@calin/client/gen/Attachment";
import type { Api } from "@calin/client/api/http";
import { createSignal } from "solid-js";
import { messageOf } from "../../app/errors";

/** One file the user picked: going up, staged on the server, or refused. */
export type Staged = {
  key: number;
  name: string;
  size: number;
  /** When it was picked, in ms: the server keeps it a day from then. */
  at: number;
  state: "uploading" | "ready" | "failed";
  /** The staged upload, once the server accepted it. */
  attachment?: Attachment;
  /** Why the server refused it. */
  error?: string;
};

/** A staged file as a box that outlives its page remembers it. */
export type KeptFile = { at: number; attachment: Attachment };

/** How long the server keeps an upload that was never sent (`calin-core/src/attachments.rs`). */
const STAGED_FOR_MS = 24 * 60 * 60 * 1000;

const stagedFrom = (key: number, { at, attachment }: KeptFile): Staged => ({
  key,
  name: attachment.name,
  size: attachment.size,
  at,
  state: "ready",
  attachment,
});

/**
 * The files staged for the next message (workspace spec, section 1), for any box that sends one:
 * the new-task page and a task's message box. Each file goes up the moment it is picked
 * (`POST /attachments`); removing one forgets it on the server. The ids go in the message's
 * `attachments` and the files are cleared once it is sent. The server judges each file; this
 * keeps its words for the chip.
 *
 * A task's message box makes its own list, so leaving the page drops it (the server sweeps what
 * was staged within a day), unlike the typed text. The new-task page's list lives as long as the
 * app and is `kept` in this browser, so its files come back with the text.
 */
export function createStaging(
  api: Pick<Api, "uploadAttachment" | "forgetAttachment">,
  kept?: { files: readonly KeptFile[]; save: (files: readonly KeptFile[]) => void },
) {
  const initial = (kept?.files ?? []).map((file, key) => stagedFrom(key, file));
  const [items, setItems] = createSignal<readonly Staged[]>(initial);
  const [dragging, setDragging] = createSignal(false);
  let next = initial.length;
  // The list as a plain value, for the callbacks (an upload that ends, a discard) that are not
  // a place to read a signal.
  let latest: readonly Staged[] = initial;
  const update = (change: (known: readonly Staged[]) => readonly Staged[]) => {
    latest = change(latest);
    setItems(latest);
    kept?.save(
      latest.flatMap(({ at, attachment }) =>
        attachment === undefined ? [] : [{ at, attachment }],
      ),
    );
  };

  const patch = (key: number, change: Partial<Staged>) =>
    update((known) => known.map((one) => (one.key === key ? { ...one, ...change } : one)));
  const forget = (id: string) => api.forgetAttachment(id).catch(() => undefined);

  const add = (list: FileList | readonly File[] | null | undefined): void => {
    for (const file of Array.from(list ?? [])) {
      const key = next++;
      update((known) => [
        ...known,
        { key, name: file.name, size: file.size, at: Date.now(), state: "uploading" },
      ]);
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
    /** After a send of `sent`: the server has taken the files, so there is nothing to forget. */
    clear: (sent: readonly Staged[] = latest): void =>
      update((known) => known.filter((one) => !sent.some(({ key }) => key === one.key))),
    /** Files the server staged again (a queued message taken back): ready to send at once. */
    restore: (attachments: readonly Attachment[]): void => {
      for (const attachment of attachments) {
        const staged = stagedFrom(next++, { at: Date.now(), attachment });
        update((known) => [...known, staged]);
      }
    },
    /** Marks the files the server no longer keeps; true when there was one. */
    expire: (): boolean => {
      const gone = (one: Staged) => one.state === "ready" && Date.now() - one.at >= STAGED_FOR_MS;
      if (!latest.some(gone)) return false;
      update((known) =>
        known.map((one) =>
          gone(one)
            ? {
                ...one,
                state: "failed",
                attachment: undefined,
                error: "an unsent file is kept for a day; attach it again",
              }
            : one,
        ),
      );
      return true;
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
