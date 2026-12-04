import { createSignal, type Accessor } from "solid-js";
import type { Attachment } from "@calin/client/gen/Attachment";
import { errorMessage } from "./errors";

// Files sent with a message: workspace spec, section 1. The server decides
// what a file is; the limits are checked here too, so a file that cannot go
// says so at once instead of after its upload.

/** Where picked files are staged until the message that carries them is sent. */
export type Uploads = {
  upload(file: File): Promise<Attachment>;
  /** Forgets a staged file the reader took back. */
  forget(id: string): Promise<void>;
};

/** For a box with nowhere to upload to: it shows no attach button, so this is never asked. */
export const NO_UPLOADS: Uploads = {
  upload: () => Promise.reject(new Error("Files cannot be attached here.")),
  forget: () => Promise.resolve(),
};

const MB = 1024 * 1024;
export const MAX_FILE_BYTES = 20 * MB;
export const MAX_MESSAGE_BYTES = 50 * MB;
export const MAX_MESSAGE_FILES = 10;

/** "12 B", "3 KB", "1.5 MB": a size as a person reads it. Pure. */
export function sizeWords(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < MB) return `${Math.ceil(bytes / 1024)} KB`;
  return `${(bytes / MB).toFixed(1)} MB`;
}

export const isImage = (contentType: string): boolean => contentType.startsWith("image/");

/** One file the reader picked: on its way, staged, or refused. */
export type Picked = {
  key: number;
  name: string;
  size: number;
  /** An object URL showing an image before it is sent. */
  preview?: string;
  state: "uploading" | "ready" | "failed";
  attachment?: Attachment;
  error?: string;
};

/**
 * Why a file cannot join those already picked, or `undefined` when it can.
 * Refused files do not count against the limits. Pure.
 */
export function refusal(size: number, picked: readonly Picked[]): string | undefined {
  if (size === 0) return "The file is empty.";
  if (size > MAX_FILE_BYTES) return `Larger than ${MAX_FILE_BYTES / MB} MB.`;
  const kept = picked.filter((one) => one.state !== "failed");
  if (kept.length >= MAX_MESSAGE_FILES)
    return `A message carries at most ${MAX_MESSAGE_FILES} files.`;
  const total = kept.reduce((sum, one) => sum + one.size, size);
  if (total > MAX_MESSAGE_BYTES)
    return `The files of a message weigh at most ${MAX_MESSAGE_BYTES / MB} MB together.`;
  return undefined;
}

/**
 * Files from a paste: only when nothing textual came with them, so pasting
 * cells or styled text from another program still pastes its text. Pure.
 */
export function pastedFiles(data: DataTransfer | null): File[] {
  if (!data || data.files.length === 0) return [];
  if (data.types.includes("text/plain")) return [];
  return Array.from(data.files);
}

const preview = (file: File): string | undefined =>
  isImage(file.type) && typeof URL.createObjectURL === "function"
    ? URL.createObjectURL(file)
    : undefined;

const release = (picked: Picked): void => {
  if (picked.preview !== undefined) URL.revokeObjectURL(picked.preview);
};

/**
 * The files picked for the next message. Each one uploads as soon as it is
 * picked; the message names the staged ones when it is sent.
 */
// A class rather than a closure of functions: each method then stands, and is measured, on its own.
export class AttachmentTray {
  readonly items: Accessor<readonly Picked[]>;
  private readonly setItems: (update: (items: readonly Picked[]) => readonly Picked[]) => void;
  private readonly uploads: Uploads;
  private next = 0;

  constructor(uploads: Uploads) {
    this.uploads = uploads;
    const [items, setItems] = createSignal<readonly Picked[]>([]);
    this.items = items;
    this.setItems = (update) => setItems((current) => update(current));
  }

  add(files: Iterable<File>): void {
    for (const file of files) this.addOne(file);
  }

  /** Takes a file back; a staged one is forgotten by the server too. */
  remove(key: number): void {
    const picked = this.items().find((one) => one.key === key);
    if (!picked) return;
    release(picked);
    this.setItems((items) => items.filter((one) => one.key !== key));
    // Nothing to undo if this fails: an upload never sent is swept after a day.
    if (picked.attachment) void this.uploads.forget(picked.attachment.id).catch(() => undefined);
  }

  /** Empties the tray once its files went with a message. */
  sent(): void {
    for (const picked of this.items()) release(picked);
    this.setItems(() => []);
  }

  /** The staged files, for the message that carries them. */
  ids(): string[] {
    return this.items().flatMap((one) => (one.attachment ? [one.attachment.id] : []));
  }

  uploading(): boolean {
    return this.items().some((one) => one.state === "uploading");
  }

  private addOne(file: File): void {
    const key = this.next++;
    const refused = refusal(file.size, this.items());
    const picked: Picked = {
      key,
      name: file.name || "pasted file",
      size: file.size,
      state: refused === undefined ? "uploading" : "failed",
      error: refused,
      preview: refused === undefined ? preview(file) : undefined,
    };
    this.setItems((items) => [...items, picked]);
    if (refused === undefined) void this.upload(key, file);
  }

  private async upload(key: number, file: File): Promise<void> {
    try {
      const attachment = await this.uploads.upload(file);
      this.patch(key, { state: "ready", attachment, name: attachment.name });
      // Removed while it was on its way: the server must not keep it.
      if (!this.items().some((one) => one.key === key)) {
        void this.uploads.forget(attachment.id).catch(() => undefined);
      }
    } catch (reason) {
      this.patch(key, { state: "failed", error: errorMessage(reason) });
    }
  }

  private patch(key: number, change: Partial<Picked>): void {
    this.setItems((items) => items.map((one) => (one.key === key ? { ...one, ...change } : one)));
  }
}
