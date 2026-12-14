import type { ChangeStatus } from "@calin/client/gen/ChangeStatus";
import type { PullRequestFileDiff } from "@calin/client/gen/PullRequestFileDiff";
import { createEffect, createMemo, createSignal, For, Show } from "solid-js";
import { Icon } from "../../ui/Icon";
import { DiffLines } from "../changes/DiffLines";
import type { PatchColors } from "../changes/fileDiff";
import { LineCounts } from "../changes/LineCounts";
import { BINARY_NOTE, patchRows } from "../changes/lineDiff";
import type { PreviewModel } from "./previewModel";

/** A file whose patch is longer than this (characters) starts folded: a click opens it. */
export const FOLD_OVER = 20_000;

const STATUS: Record<ChangeStatus, { word: string; color: string }> = {
  added: { word: "added", color: "text-diff-added" },
  deleted: { word: "deleted", color: "text-diff-removed" },
  renamed: { word: "renamed", color: "text-muted" },
  modified: { word: "modified", color: "text-muted" },
  untracked: { word: "added", color: "text-diff-added" },
};

/**
 * One changed file: its path, what happened to it and the lines it gained and lost, over its
 * diff. The header folds the diff. Everything here is outside text, shown as text only.
 */
function FileBox(props: { file: PullRequestFileDiff; phone: boolean }) {
  const hasLines = () => !props.file.binary && props.file.patch !== "";
  const [open, setOpen] = createSignal(props.file.patch.length <= FOLD_OVER);
  const rows = createMemo(() => patchRows(props.file.patch));
  const status = () => STATUS[props.file.status];
  // The colours come after the lines: an open file reads plain until its grammar is loaded.
  const [colors, setColors] = createSignal<PatchColors>({ old: [], new: [] });
  createEffect(
    () => [open(), props.file.path, rows()] as const,
    ([shown, path, lines]) => {
      let current = true;
      if (!shown || lines.length === 0) return;
      void import("../changes/fileDiff")
        .then(({ loadPatchColors }) => loadPatchColors(path, lines))
        .then((loaded) => {
          if (current) setColors(loaded);
        });
      return () => {
        current = false;
      };
    },
  );
  return (
    <div class="overflow-hidden rounded-box border border-line bg-card">
      <button
        type="button"
        class="flex min-h-11 w-full items-center gap-2 px-3 py-2 text-left desk:min-h-0"
        aria-expanded={open() ? "true" : "false"}
        onClick={() => setOpen((now) => !now)}
      >
        <Icon name={open() ? "unfolded" : "folded"} size={16} />
        <span class="min-w-0 flex-1 font-code text-mono break-all">
          <Show when={props.file.old_path}>{(old) => <>{old()} → </>}</Show>
          {props.file.path}
        </span>
        <span class={["flex-none text-label", status().color]}>{status().word}</span>
        <LineCounts added={props.file.added} removed={props.file.removed} />
      </button>
      <Show when={open()}>
        <div class="overflow-x-auto border-t border-line py-1">
          <Show
            when={hasLines()}
            fallback={
              <p class="m-0 px-4 py-2 text-muted">
                {props.file.binary ? BINARY_NOTE : "No line changed."}
              </p>
            }
          >
            <DiffLines rows={rows()} old={colors().old} new={colors().new} compact={props.phone} />
          </Show>
        </div>
      </Show>
    </div>
  );
}

/**
 * The "Files changed" page of a pull request's preview: each changed file with its diff, read
 * only. The diff that was kept shows at once while it is read again; the page says when GitHub's
 * diff is too large to be shown in full.
 */
export function FilesChanged(props: { model: PreviewModel; phone: boolean }) {
  const model = () => props.model;
  return (
    <Show
      when={model().diff()}
      fallback={
        <Show when={model().diffError()} fallback={<p class="m-0 text-muted">Loading…</p>}>
          {(text) => (
            <p role="alert" class="m-0 text-error">
              {text()}
            </p>
          )}
        </Show>
      }
    >
      {(diff) => (
        <>
          <For
            each={diff().files}
            fallback={<p class="m-0 text-muted">No file is changed in this pull request.</p>}
          >
            {(file) => <FileBox file={file} phone={props.phone} />}
          </For>
          <Show when={diff().truncated}>
            <p class="m-0 text-muted">
              The diff is too large to show in full:{" "}
              <Show when={model().header()?.url} fallback="open it on GitHub">
                {(url) => (
                  <a href={`${url()}/files`} target="_blank" rel="noreferrer">
                    open it on GitHub
                  </a>
                )}
              </Show>
              .
            </p>
          </Show>
        </>
      )}
    </Show>
  );
}
