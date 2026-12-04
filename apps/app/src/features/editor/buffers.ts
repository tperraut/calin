import { HttpError, type Api } from "@calin/client/api/http";
import type { FileContent } from "@calin/client/gen/FileContent";
import { sizeWords } from "@calin/client/sizes";
import { createSignal } from "solid-js";
import type { FileTarget } from "../changes/changes";

/** What stands between an open file and the file on disk. */
export type BufferNotice =
  /** A save was refused (409): the file changed on disk since it was read. */
  { kind: "changed"; message: string } | { kind: "error"; message: string };

/** One open file: what the server last said about it, and the user's text. */
export type Buffer = {
  key: string;
  target: FileTarget;
  readOnly: boolean;
  /** `text` once it can be edited; otherwise why it cannot be shown. */
  load: "loading" | "text" | { why: string };
  /** The `hash` of the content `saved` came from (api.rs: sent back as `expected_hash`). */
  hash?: string;
  saved: string;
  text: string;
  saving: boolean;
  notice?: BufferNotice;
  /** Moves when the text was replaced from outside the editor: the editor then takes `text`. */
  revision: number;
};

export const bufferKey = (target: Pick<FileTarget, "sessionRepoId" | "path">): string =>
  `${target.sessionRepoId}\n${target.path}`;

export const isDirty = (buffer: Buffer): boolean =>
  buffer.load === "text" && buffer.text !== buffer.saved;

const messageOf = (error: unknown): string =>
  error instanceof Error ? error.message : String(error);

/** Why a file cannot be edited here, from what the server sent. */
function loadOf(content: FileContent): Buffer["load"] {
  if (content.text !== null) return "text";
  return {
    why: content.binary
      ? `A binary file (${sizeWords(content.size)}): it cannot be edited here.`
      : `This file is too large to edit here (${sizeWords(content.size)}).`,
  };
}

export const CHANGED_ON_DISK =
  "This file changed on disk since you opened it, maybe by an agent. Your edits are still here: reload the file to see its new version (your edits are dropped), or overwrite it with your version.";

export type Buffers = ReturnType<typeof createBuffers>;

/** The files open in the Editor of one task, read and saved through the server. */
export function createBuffers(api: Pick<Api, "readFile" | "writeFile">, task: string) {
  // What writers decide from: a plain copy, so a write never reads the signal.
  let current: Buffer[] = [];
  const [list, setList] = createSignal<readonly Buffer[]>([]);
  const update = (key: string, change: (buffer: Buffer) => Buffer) => {
    current = current.map((buffer) => (buffer.key === key ? change(buffer) : buffer));
    setList(current);
  };
  const find = (key: string) => current.find((buffer) => buffer.key === key);

  const read = (key: string, then: (content: FileContent, buffer: Buffer) => Buffer) => {
    const buffer = find(key);
    if (buffer === undefined) return Promise.resolve();
    return api.readFile(task, buffer.target.sessionRepoId, buffer.target.path).then(
      (content) => update(key, (now) => then(content, now)),
      (error: unknown) =>
        update(key, (now) => ({
          ...now,
          load: now.load === "loading" ? { why: messageOf(error) } : now.load,
          notice: { kind: "error", message: `Could not read the file: ${messageOf(error)}` },
        })),
    );
  };

  const write = (key: string, expected: string | undefined) => {
    const buffer = find(key);
    if (buffer === undefined || buffer.readOnly || buffer.saving) return Promise.resolve();
    const text = buffer.text;
    update(key, (now) => ({ ...now, saving: true, notice: undefined }));
    return api
      .writeFile(task, buffer.target.sessionRepoId, buffer.target.path, {
        text,
        expected_hash: expected,
      })
      .then(
        (saved) => update(key, (now) => ({ ...now, saving: false, saved: text, hash: saved.hash })),
        (error: unknown) =>
          update(key, (now) => ({
            ...now,
            saving: false,
            notice:
              error instanceof HttpError && error.status === 409
                ? { kind: "changed", message: CHANGED_ON_DISK }
                : { kind: "error", message: `Could not save: ${messageOf(error)}` },
          })),
      );
  };

  return {
    list,
    /** Shows the file in a tab, reading it the first time. `readOnly`: its repo is attached `read`. */
    open(target: FileTarget, readOnly: boolean): void {
      const key = bufferKey(target);
      if (find(key) !== undefined) return;
      current = [
        ...current,
        {
          key,
          target,
          readOnly,
          load: "loading",
          saved: "",
          text: "",
          saving: false,
          revision: 0,
        },
      ];
      setList(current);
      void read(key, (content, now) => ({
        ...now,
        load: loadOf(content),
        hash: content.hash,
        saved: content.text ?? "",
        text: content.text ?? "",
        revision: now.revision + 1,
      }));
    },
    /** Closes the tab, unsaved text included: asking first is the caller's business. */
    close(key: string): void {
      current = current.filter((buffer) => buffer.key !== key);
      setList(current);
    },
    edit(key: string, text: string): void {
      update(key, (now) => ({ ...now, text }));
    },
    /** Saves with the hash the text started from: a file changed on disk is never overwritten. */
    save(key: string): Promise<void> {
      return write(key, find(key)?.hash);
    },
    /** Drops the user's text for what is on disk now. */
    reload(key: string): Promise<void> {
      return read(key, (content, now) => ({
        ...now,
        load: loadOf(content),
        hash: content.hash,
        saved: content.text ?? "",
        text: content.text ?? "",
        notice: undefined,
        revision: now.revision + 1,
      }));
    },
    /** Saves the user's text over what is on disk now, after they chose to. */
    overwrite(key: string): Promise<void> {
      return read(key, (content, now) => ({ ...now, hash: content.hash })).then(() =>
        write(key, find(key)?.hash),
      );
    },
    dismiss(key: string): void {
      update(key, (now) => ({ ...now, notice: undefined }));
    },
  };
}
