import type { CleanupItem } from "@calin/client/gen/CleanupItem";
import type { CleanupPlan } from "@calin/client/gen/CleanupPlan";
import type { CleanupResult } from "@calin/client/gen/CleanupResult";
import { createMemo, createSignal, For, Show } from "solid-js";
import { messageOf } from "../../app/errors";
import { Button } from "../../ui/Button";
import { Check } from "../../ui/Check";
import { Dialog } from "../../ui/Dialog";
import { countWords, deletesWords, outcomeWords, unsavedWords } from "./model";

export type CleanupDialogProps = {
  plan: CleanupPlan;
  /**
   * Carries out these items; the result shows here. Without a result the work goes on elsewhere
   * (an archive, in the background) and the dialog closes.
   */
  run: (items: readonly CleanupItem[]) => Promise<CleanupResult | undefined>;
  /** Archive mode: archives the task and cleans nothing. */
  archiveOnly?: () => Promise<void>;
  onClose: () => void;
};

function ItemCard(props: { item: CleanupItem; withTask: boolean; selected: boolean }) {
  return (
    <li class="flex flex-col gap-1 rounded-box border border-line px-3 py-2">
      <span class="wrap-anywhere">
        <span class="font-code text-mono">{props.item.repo_name}</span>{" "}
        <span class="font-code text-mono text-muted">{props.item.branch}</span>
      </span>
      <Show when={props.withTask}>
        <span class="text-small text-muted wrap-anywhere">{props.item.session_title}</span>
      </Show>
      <Show when={props.selected}>
        <For each={deletesWords(props.item)}>
          {(line) => <span class="text-small wrap-anywhere">{line}</span>}
        </For>
      </Show>
      <Show when={unsavedWords(props.item)}>
        {(lost) => (
          <span class="text-small" style={{ color: "var(--c-state-question)" }}>
            {props.selected ? `Discards ${lost()}.` : `Excluded. Keeps ${lost()}.`}
          </span>
        )}
      </Show>
    </li>
  );
}

function createSelection(items: () => readonly CleanupItem[]) {
  const [discardFiles, setDiscardFiles] = createSignal(false);
  const [discardCommits, setDiscardCommits] = createSignal(false);
  const included = (item: CleanupItem) =>
    (item.uncommitted === 0 || discardFiles()) && (item.unsaved_commits === 0 || discardCommits());
  const selected = createMemo(() => items().filter(included));
  return { discardFiles, setDiscardFiles, discardCommits, setDiscardCommits, included, selected };
}

function CleanupPreview(props: {
  plan: CleanupPlan;
  selection: ReturnType<typeof createSelection>;
  busy: boolean;
  archive: boolean;
}) {
  return (
    <>
      <Show when={props.plan.items.length > 0}>
        <p class="m-0 text-muted">
          {props.archive
            ? "Every repo of this task is merged or empty. Calin archives the task before cleaning up the selected items."
            : "Calin cleans up only archived tasks. Review the selected worktrees and branches before deleting them."}
        </p>
        <Show when={props.plan.items.some((item) => item.uncommitted > 0)}>
          <Check
            label="Include worktrees with uncommitted files and discard the changes"
            checked={props.selection.discardFiles()}
            onChange={props.selection.setDiscardFiles}
            disabled={props.busy}
          />
        </Show>
        <Show when={props.plan.items.some((item) => item.unsaved_commits > 0)}>
          <Check
            label="Include items with unpushed commits and discard those commits"
            checked={props.selection.discardCommits()}
            onChange={props.selection.setDiscardCommits}
            disabled={props.busy}
          />
        </Show>
        <ul class="m-0 flex list-none flex-col gap-2 p-0">
          <For each={props.plan.items}>
            {(item) => (
              <ItemCard
                item={item}
                withTask={!props.archive}
                selected={props.selection.included(item)}
              />
            )}
          </For>
        </ul>
      </Show>
      <Show when={props.plan.skipped.length > 0}>
        <details class="text-small">
          <summary class="flex min-h-11 cursor-pointer items-center desk:min-h-0">
            Left as they are ({props.plan.skipped.length})
          </summary>
          <ul class="m-0 mt-2 flex list-none flex-col gap-1 p-0">
            <For each={props.plan.skipped}>
              {(skip) => (
                <li class="wrap-anywhere text-muted">
                  <span class="font-code text-mono">{skip.repo_name}</span> {skip.branch} (
                  {skip.session_title}): {skip.reason}
                </li>
              )}
            </For>
          </ul>
        </details>
      </Show>
      <Show when={props.plan.items.length > 0}>
        <p class="m-0 text-small font-semibold" aria-live="polite">
          {props.selection.selected().length === 0
            ? "Nothing selected"
            : `Delete ${countWords(props.selection.selected())}`}
        </p>
      </Show>
    </>
  );
}

function CleanupResults(props: { plan: CleanupPlan; result: CleanupResult }) {
  return (
    <>
      <ul class="m-0 flex list-none flex-col gap-2 p-0">
        <For each={props.result.items}>
          {(outcome) => {
            const item = props.plan.items.find(
              (one) =>
                one.session_id === outcome.session_id &&
                one.session_repo_id === outcome.session_repo_id,
            );
            return (
              <li class="flex flex-col gap-1 rounded-box border border-line px-3 py-2">
                <span class="font-code text-mono wrap-anywhere">
                  {item?.repo_name ?? outcome.session_repo_id} {outcome.branch}
                </span>
                <span
                  class={[
                    "text-small wrap-anywhere",
                    outcome.refused === undefined ? "" : "text-error",
                  ]}
                >
                  {outcomeWords(outcome)}
                </span>
              </li>
            );
          }}
        </For>
      </ul>
      <Show when={props.result.items.length === 0}>
        <p class="m-0 text-muted">Nothing was cleaned up.</p>
      </Show>
    </>
  );
}

function previewTitle(archive: boolean, plan: CleanupPlan, selected: readonly CleanupItem[]) {
  if (plan.items.length === 0) return "Nothing to clean up";
  if (selected.length === 0) return archive ? "Archive and clean up?" : "Choose what to clean up";
  const what = countWords(selected);
  return archive ? `Archive, and clean up ${what}?` : `Clean up ${what}?`;
}

export function CleanupDialog(props: CleanupDialogProps) {
  const [busy, setBusy] = createSignal(false);
  const [problem, setProblem] = createSignal<string | undefined>();
  const [result, setResult] = createSignal<CleanupResult | undefined>();
  const selection = createSelection(() => props.plan.items);
  const archive = () => props.archiveOnly !== undefined;
  const disabled = () => busy() || selection.selected().length === 0;
  const title = createMemo(() =>
    result() ? "Clean-up done" : previewTitle(archive(), props.plan, selection.selected()),
  );

  const attempt = async (work: () => Promise<void>) => {
    setBusy(true);
    setProblem(undefined);
    try {
      await work();
    } catch (error) {
      setProblem(messageOf(error));
    } finally {
      setBusy(false);
    }
  };
  const confirm = () => {
    if (disabled()) return;
    const chosen = selection.selected();
    void attempt(async () => {
      const got = await props.run(chosen);
      if (got === undefined) return props.onClose();
      setResult(got);
    });
  };
  const close = () => {
    if (!busy()) props.onClose();
  };

  return (
    <Dialog open label={title()} onClose={close}>
      <h2 class="m-0 text-title font-semibold">{title()}</h2>
      <Show
        when={result()}
        fallback={
          <CleanupPreview
            archive={archive()}
            plan={props.plan}
            selection={selection}
            busy={busy()}
          />
        }
      >
        {(done) => <CleanupResults plan={props.plan} result={done()} />}
      </Show>
      <Show when={problem()}>
        {(text) => (
          <p role="alert" class="m-0 text-small whitespace-pre-line text-error">
            {text()}
          </p>
        )}
      </Show>
      <div class="flex flex-wrap justify-end gap-2">
        <Show
          when={!result()}
          fallback={
            <Button variant="primary" onClick={close}>
              Close
            </Button>
          }
        >
          <Button disabled={busy()} onClick={close}>
            {props.plan.items.length === 0 ? "Close" : "Cancel"}
          </Button>
          <Show when={props.archiveOnly}>
            {(archiveOnly) => (
              <Button
                disabled={busy()}
                onClick={() =>
                  void attempt(async () => {
                    await archiveOnly()();
                    props.onClose();
                  })
                }
              >
                Archive only
              </Button>
            )}
          </Show>
          <Show when={props.plan.items.length > 0}>
            <Button variant="primary" disabled={disabled()} onClick={confirm}>
              {archive() ? "Archive and clean up" : "Clean up"}
            </Button>
          </Show>
        </Show>
      </div>
    </Dialog>
  );
}
