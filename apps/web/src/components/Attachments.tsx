import { createSignal, For, Show } from "solid-js";
import type { JSX } from "@solidjs/web";
import type { Attachment } from "@calin/client/gen/Attachment";
import {
  isImage,
  pastedFiles,
  sizeWords,
  type AttachmentTray,
  type Picked,
} from "../lib/attachments";
import { errorMessage } from "../lib/errors";
import { Icon } from "./Icon";

// Attachments: workspace spec, section 1. The tray's chips under a message box,
// and the files a sent message carried, in the transcript.

/**
 * A button that opens the file picker (on a phone: the photo library, the
 * camera or the files). No `accept`: the server judges each file by its bytes.
 */
export function AttachButton(props: { tray: AttachmentTray; disabled?: boolean; class?: string }) {
  let input: HTMLInputElement | undefined;
  return (
    <>
      <input
        ref={(element) => (input = element)}
        type="file"
        multiple
        class="sr-only"
        tabindex="-1"
        aria-hidden="true"
        onChange={(event) => {
          const files = event.currentTarget.files;
          if (files) props.tray.add(Array.from(files));
          // The same file can be picked again after it was removed.
          event.currentTarget.value = "";
        }}
      />
      <button
        type="button"
        class={["btn btn-ghost shrink-0 px-2", props.class]}
        aria-label="Attach files"
        title="Attach files (or paste, or drop them here)"
        disabled={props.disabled}
        onClick={() => input?.click()}
      >
        <Icon name="attach" class="size-4.5" />
      </button>
    </>
  );
}

/**
 * Handlers that add dropped and pasted files to the tray, for the element
 * that holds the message box. A paste that carries text pastes the text.
 */
/** True for a drag that carries files, when the box takes them now. */
const takesDrop = (event: DragEvent, enabled: () => boolean): boolean =>
  enabled() && event.dataTransfer?.types.includes("Files") === true;

/** The files a drop or a paste hands over, if the box takes them now. */
function filesOf(event: DragEvent | ClipboardEvent, enabled: () => boolean): File[] {
  if (!enabled()) return [];
  if ("clipboardData" in event) return pastedFiles(event.clipboardData);
  return takesDrop(event, enabled) ? Array.from(event.dataTransfer?.files ?? []) : [];
}

export function dropTarget(tray: AttachmentTray, enabled: () => boolean) {
  const [over, setOver] = createSignal(false);
  const take = (event: DragEvent | ClipboardEvent): void => {
    const files = filesOf(event, enabled);
    if (files.length === 0) return;
    event.preventDefault();
    tray.add(files);
  };
  return {
    over,
    handlers: {
      onDragOver: (event: DragEvent) => {
        if (!takesDrop(event, enabled)) return;
        event.preventDefault();
        setOver(true);
      },
      onDragLeave: () => setOver(false),
      onDrop: (event: DragEvent) => {
        setOver(false);
        take(event);
      },
      onPaste: take,
    } satisfies JSX.HTMLAttributes<HTMLElement>,
  };
}

function stateWords(picked: Picked): string {
  if (picked.state === "uploading") return "Uploading…";
  if (picked.state === "failed") return picked.error ?? "Could not be attached.";
  return sizeWords(picked.size);
}

/** The files picked for the next message, each with what became of it and Remove. */
export function PickedChips(props: { tray: AttachmentTray }) {
  return (
    <Show when={props.tray.items().length > 0}>
      <ul class="flex flex-wrap gap-1.5" aria-label="Files to send" data-part="picked-files">
        <For each={props.tray.items()} keyed={(picked) => picked.key}>
          {(picked) => (
            <li
              class={[
                "flex max-w-full min-w-0 items-center gap-2 rounded-md border py-1 pr-0.5 pl-1.5 text-sm",
                picked().state === "failed"
                  ? "border-tone-danger bg-danger-soft"
                  : "border-line bg-sunken",
              ]}
            >
              <Show
                when={picked().preview}
                fallback={<Icon name="file" class="size-5 text-muted" />}
              >
                {(src) => <img src={src()} alt="" class="size-8 rounded-sm object-cover" />}
              </Show>
              <span class="flex min-w-0 flex-col">
                <span class="max-w-[14rem] truncate">{picked().name}</span>
                <span
                  class={[
                    "text-xs",
                    picked().state === "failed" ? "text-tone-danger" : "text-muted",
                  ]}
                >
                  {stateWords(picked())}
                </span>
              </span>
              <button
                type="button"
                class="btn btn-ghost shrink-0 px-2"
                aria-label={`Remove ${picked().name}`}
                onClick={() => props.tray.remove(picked().key)}
              >
                <Icon name="close" />
              </button>
            </li>
          )}
        </For>
      </ul>
    </Show>
  );
}

/** What the transcript needs to show and delete the files of sent messages. */
export type SentFiles = {
  url: (attachmentId: string) => string;
  deleted: (attachmentId: string) => boolean;
  delete?: (attachmentId: string) => Promise<void>;
};

/** Deleting a sent file asks once more: the first press arms it, the second deletes. */
function DeleteFile(props: { name: string; onDelete: () => Promise<void> }) {
  const [error, setError] = createSignal<string>();
  const [busy, setBusy] = createSignal(false);
  const [armed, setArmed] = createSignal(false);
  async function remove(): Promise<void> {
    setBusy(true);
    setError(undefined);
    try {
      await props.onDelete();
    } catch (reason) {
      setError(errorMessage(reason));
    } finally {
      setBusy(false);
      setArmed(false);
    }
  }
  return (
    <>
      <Show
        when={armed()}
        fallback={
          <button
            type="button"
            class="btn btn-ghost shrink-0 px-2"
            aria-label={`Delete ${props.name}`}
            title="Delete this file from the server"
            onClick={() => setArmed(true)}
          >
            <Icon name="trash" />
          </button>
        }
      >
        <button
          type="button"
          class="btn shrink-0 gap-1.5 px-2 text-xs text-tone-danger"
          aria-label={`Confirm: delete ${props.name} from the server`}
          ref={(element) => queueMicrotask(() => element.focus())}
          disabled={busy()}
          onClick={() => void remove()}
          onBlur={() => setArmed(busy())}
        >
          <Icon name="trash" />
          Delete?
        </button>
      </Show>
      <Show when={error()}>
        {(message) => <span class="text-xs text-tone-danger">{message()}</span>}
      </Show>
    </>
  );
}

/** One file a message carried: an image as a thumbnail, anything else as a named chip. */
function SentFile(props: { file: Attachment; files: SentFiles }) {
  const gone = () => props.files.deleted(props.file.id);
  const url = () => props.files.url(props.file.id);
  return (
    <li class="flex min-w-0 items-center gap-1 rounded-md border border-line bg-surface p-1 text-sm">
      <Show
        when={!gone()}
        fallback={
          <span class="flex min-h-11 items-center gap-2 px-1.5 text-muted lg:min-h-8">
            <Icon name="file" />
            <span class="max-w-[14rem] truncate line-through">{props.file.name}</span>
            <span class="text-xs">deleted</span>
          </span>
        }
      >
        <Show
          when={isImage(props.file.content_type)}
          fallback={
            <a
              href={url()}
              download={props.file.name}
              class="flex min-h-11 min-w-0 items-center gap-2 rounded-sm px-1.5 hover:bg-sunken lg:min-h-8"
            >
              <Icon name="file" class="size-4 text-muted" />
              <span class="max-w-[14rem] truncate">{props.file.name}</span>
              <span class="text-xs text-muted">{sizeWords(props.file.size)}</span>
            </a>
          }
        >
          <a
            href={url()}
            target="_blank"
            rel="noopener"
            class="block rounded-sm"
            title={`${props.file.name}, ${sizeWords(props.file.size)}`}
          >
            <img
              src={url()}
              alt={props.file.name}
              loading="lazy"
              class="h-24 max-w-48 rounded-sm object-cover"
            />
          </a>
        </Show>
        <Show when={props.files.delete}>
          {(remove) => (
            <DeleteFile name={props.file.name} onDelete={() => remove()(props.file.id)} />
          )}
        </Show>
      </Show>
    </li>
  );
}

/** The files a sent message carried. */
export function SentAttachments(props: { attachments: readonly Attachment[]; files: SentFiles }) {
  return (
    <ul
      class="mt-2 flex flex-wrap items-start gap-1.5"
      aria-label="Attached files"
      data-part="sent-files"
    >
      <For each={props.attachments} keyed={(file) => file.id}>
        {(file) => <SentFile file={file()} files={props.files} />}
      </For>
    </ul>
  );
}
