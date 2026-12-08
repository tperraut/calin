// One agent, skill or slash command's file at full size. The file is read by the entry's identity
// (never a path), and its text is shown as text: the Markdown parser never makes HTML.
import type { CatalogEntry } from "@calin/client/gen/CatalogEntry";
import type { CatalogFile } from "@calin/client/gen/CatalogFile";
import { createEffect, createMemo, createSignal, Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { Button } from "../../ui/Button";
import { FullSizeDialog } from "../../ui/FullSizeDialog";
import { Editors } from "../details/OpenIn";
import { Markdown } from "../flow/Markdown";
import {
  entryParam,
  parseEntryParam,
  SOURCES,
  splitFrontMatter,
  type EntryId,
} from "./catalogEntry";

/** The text of an entry's file: undefined while it is read, or why it could not be. */
function useCatalogFile(id: () => EntryId) {
  const { api } = useContext(AppDataContext);
  const [file, setFile] = createSignal<CatalogFile | undefined>();
  const [problem, setProblem] = createSignal<string | undefined>();
  // Through a memo on the address's text: the read starts again only for another entry.
  createEffect(
    createMemo(() => entryParam(id())),
    (param) => {
      const { kind, name, source } = parseEntryParam(param) as EntryId;
      let current = true;
      setFile(undefined);
      setProblem(undefined);
      api.readCatalogFile(kind, name, source).then(
        (read) => {
          if (current) setFile(read);
        },
        (error: unknown) => {
          if (current) setProblem(messageOf(error));
        },
      );
      return () => {
        current = false;
      };
    },
  );
  return { file, problem };
}

function FileBody(props: { file: CatalogFile; raw: boolean }) {
  const parts = createMemo(() => splitFrontMatter(props.file.text));
  return (
    <div class="mx-auto flex w-full max-w-3xl flex-col gap-3">
      <Show when={props.file.truncated}>
        <p role="status" class="m-0 text-small text-muted">
          The file is larger than Calin reads: this is its first part.
        </p>
      </Show>
      <Show
        when={!props.raw}
        fallback={
          <pre
            aria-label="Raw text"
            class="m-0 font-code text-mono break-words whitespace-pre-wrap"
          >
            {props.file.text}
          </pre>
        }
      >
        <Show when={parts().front}>
          {(front) => (
            <pre
              aria-label="Front matter"
              class="m-0 rounded-small border border-line bg-panel p-3 font-code text-mono break-words whitespace-pre-wrap text-muted"
            >
              {front()}
            </pre>
          )}
        </Show>
        <Markdown text={parts().body} look="document" />
      </Show>
    </div>
  );
}

/**
 * The open entry. `id` comes from the address, so it opens from a link and after a reload;
 * `entry` is the catalog's line for it, which holds the file's path for the editor buttons.
 */
export function CatalogFileDialog(props: {
  id: EntryId;
  entry: CatalogEntry | undefined;
  onClose: () => void;
}) {
  const { file, problem } = useCatalogFile(() => props.id);
  const [raw, setRaw] = createSignal(false);
  return (
    <FullSizeDialog
      open
      label={`${props.id.name}, full size`}
      onClose={props.onClose}
      title={<span class="font-code text-mono text-accent">{props.id.name}</span>}
      meta={
        <span class="text-small text-muted">
          {props.id.kind} · {SOURCES[props.id.source]}
        </span>
      }
      actions={
        <>
          <Button selected={raw()} onClick={() => setRaw(!raw())}>
            Raw
          </Button>
          <Editors path={props.entry?.path ?? undefined} />
        </>
      }
    >
      <Show
        when={file()}
        fallback={
          <Show when={problem()} fallback={<p class="m-0 text-muted">Loading…</p>}>
            {(text) => (
              <p role="alert" class="m-0 text-error">
                {text()}
              </p>
            )}
          </Show>
        }
      >
        {(read) => <FileBody file={read()} raw={raw()} />}
      </Show>
    </FullSizeDialog>
  );
}
