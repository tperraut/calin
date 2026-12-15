import type { CleanupItem } from "@calin/client/gen/CleanupItem";
import type { CleanupPlan } from "@calin/client/gen/CleanupPlan";
import type { CleanupResult } from "@calin/client/gen/CleanupResult";
import { createSignal, For, Match, Show, Switch } from "solid-js";
import { messageOf } from "../../app/errors";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";
import { countWords, deletesWords, isUnsaved, outcomeWords, unsavedWords } from "./model";

export type CleanupDialogProps = {
  /** Archiving a task offers it with "Archive only"; Settings offers it on its own. */
  mode: "archive" | "settings";
  plan: CleanupPlan;
  /**
   * Carries out these items; the result shows here. Without a result the work goes on elsewhere
   * (an archive, in the background) and the dialog closes.
   */
  run: (
    items: readonly CleanupItem[],
    discardUnsaved: boolean,
  ) => Promise<CleanupResult | undefined>;
  /** Archive mode: archives the task and cleans nothing. */
  archiveOnly?: () => Promise<void>;
  onClose: () => void;
};

/** The heading of each step after the first, which is also the dialog's accessible name. */
const LABELS: Readonly<Record<string, string>> = {
  unsaved: "Delete work nothing else has?",
  done: "Clean-up done",
};

function ItemCard(props: { item: CleanupItem; withTask: boolean }) {
  return (
    <li class="flex flex-col gap-1 rounded-box border border-line px-3 py-2">
      <span class="wrap-anywhere">
        <span class="font-code text-mono">{props.item.repo_name}</span>{" "}
        <span class="font-code text-mono text-muted">{props.item.branch}</span>
      </span>
      <Show when={props.withTask}>
        <span class="text-small text-muted wrap-anywhere">{props.item.session_title}</span>
      </Show>
      <For each={deletesWords(props.item)}>
        {(line) => <span class="text-small wrap-anywhere">{line}</span>}
      </For>
      <Show when={unsavedWords(props.item)}>
        {(lost) => (
          <span class="text-small" style={{ color: "var(--c-state-question)" }}>
            Holds {lost()}: lost if deleted.
          </span>
        )}
      </Show>
    </li>
  );
}

/**
 * The clean-up of merged work (workspace spec, section 2, "Cleaning up merged work"): it lists
 * exactly what goes, asks a second time before work nothing else has is deleted, then says what
 * was done and what was refused. Archiving a task and Settings, Worktrees both open it.
 */
export function CleanupDialog(props: CleanupDialogProps) {
  const [step, setStep] = createSignal<"list" | "unsaved" | "done">("list");
  const [busy, setBusy] = createSignal(false);
  const [problem, setProblem] = createSignal<string | undefined>();
  const [result, setResult] = createSignal<CleanupResult | undefined>();
  const items = () => props.plan.items;
  const unsaved = () => items().filter(isUnsaved);
  const saved = () => items().filter((item) => !isUnsaved(item));
  const archive = () => props.mode === "archive";
  const title = () => {
    if (items().length === 0) return "Nothing to clean up";
    const what = countWords(items());
    return archive() ? `Archive, and clean up ${what}?` : `Clean up ${what}?`;
  };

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
  const run = (chosen: readonly CleanupItem[], discard: boolean) =>
    attempt(async () => {
      const got = await props.run(chosen, discard);
      if (got === undefined) return props.onClose();
      setResult(got);
      setStep("done");
    });
  const confirm = () => {
    if (unsaved().length > 0) setStep("unsaved");
    else void run(items(), false);
  };
  const close = () => {
    if (!busy()) props.onClose();
  };

  return (
    <Dialog open label={LABELS[step()] ?? title()} onClose={close}>
      <Switch>
        <Match when={step() === "list"}>
          <h2 class="m-0 text-title font-semibold">{title()}</h2>
          <Show when={items().length > 0}>
            <p class="m-0 text-muted">
              {archive()
                ? "Every repo of this task is merged or empty. Calin deletes only what is listed: the folders on this machine, and the branches it made for this task."
                : "The worktrees of archived tasks, and the branches Calin made for them once merged. Nothing an active task uses is touched."}
            </p>
            <ul class="m-0 flex list-none flex-col gap-2 p-0">
              <For each={items()}>{(item) => <ItemCard item={item} withTask={!archive()} />}</For>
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
        </Match>
        <Match when={step() === "unsaved"}>
          <h2 class="m-0 text-title font-semibold">{LABELS.unsaved}</h2>
          <p class="m-0 text-muted">
            {unsaved().length === 1
              ? "This one holds work that is not committed or not on any remote. Deleting it loses that work for good."
              : `These ${unsaved().length} hold work that is not committed or not on any remote. Deleting them loses that work for good.`}
          </p>
          <ul class="m-0 flex list-none flex-col gap-2 p-0">
            <For each={unsaved()}>{(item) => <ItemCard item={item} withTask={!archive()} />}</For>
          </ul>
        </Match>
        <Match when={step() === "done"}>
          <h2 class="m-0 text-title font-semibold">{LABELS.done}</h2>
          <ul class="m-0 flex list-none flex-col gap-2 p-0">
            <For each={result()?.items ?? []}>
              {(outcome) => {
                const item = items().find(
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
          <Show when={(result()?.items.length ?? 0) === 0}>
            <p class="m-0 text-muted">Nothing was cleaned up.</p>
          </Show>
        </Match>
      </Switch>
      <Show when={problem()}>
        {(text) => (
          <p role="alert" class="m-0 text-small whitespace-pre-line text-error">
            {text()}
          </p>
        )}
      </Show>
      <div class="flex flex-wrap justify-end gap-2">
        <Switch>
          <Match when={step() === "list"}>
            <Button disabled={busy()} onClick={close}>
              {items().length === 0 && !archive() ? "Close" : "Cancel"}
            </Button>
            <Show when={archive() && props.archiveOnly}>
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
            <Show when={items().length > 0}>
              <Button variant="primary" disabled={busy()} onClick={confirm}>
                {archive() ? "Archive and clean up" : "Clean up"}
              </Button>
            </Show>
          </Match>
          <Match when={step() === "unsaved"}>
            <Button disabled={busy()} onClick={() => setStep("list")}>
              Back
            </Button>
            <Button disabled={busy()} onClick={() => void run(saved(), false)}>
              {saved().length === 0
                ? archive()
                  ? "Archive only"
                  : "Delete none"
                : "Leave them out"}
            </Button>
            <Button variant="primary" disabled={busy()} onClick={() => void run(items(), true)}>
              {unsaved().length === 1 ? "Delete it too" : "Delete them too"}
            </Button>
          </Match>
          <Match when={step() === "done"}>
            <Button variant="primary" onClick={close}>
              Close
            </Button>
          </Match>
        </Switch>
      </div>
    </Dialog>
  );
}
