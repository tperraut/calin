import type { MergeMethod } from "@calin/client/gen/MergeMethod";
import type { PullRequestDetail } from "@calin/client/gen/PullRequestDetail";
import { createMemo, createSignal, For, Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { Button } from "../../ui/Button";
import { Icon } from "../../ui/Icon";
import { Tooltip } from "../../ui/Tooltip";
import {
  METHOD_LABEL,
  allowedMethods,
  changesBlock,
  copilotBlock,
  defaultMethod,
  mergeBlock,
  readyBlock,
  type Blocker,
  type PullEntry,
} from "./merge";
import { MergeDialog } from "./MergeDialog";
import { createPullActions } from "./pullActions";
import type { WorkStore } from "./work";

/**
 * What can be done to the pull request: mark a draft ready, ask Copilot for a review, or merge a
 * ready one after a confirmation that names it and the method. The rules and the writes are in
 * `merge.ts` and `pullActions.ts`. A merged or closed pull request shows only Copilot review,
 * blocked with its reason.
 *
 * Drawn into a row that wraps (the preview's header; on a phone the top of its body, so the
 * header stays short): the buttons are one item of it, and the reason a button is blocked, or the error, is a line of its own
 * under the row.
 */
export function PullRequestActions(props: {
  detail: PullRequestDetail;
  work: WorkStore;
  /** Reads the pull request again; resolves to it, or `undefined` when the read failed. */
  reload: () => Promise<PullRequestDetail | undefined>;
  phone: boolean;
}) {
  const { api } = useContext(AppDataContext);
  const repoName = (pull: { repo_id: string }) => props.work.repoName(pull);
  // The row of the lists behind the preview follows: its State column reads the lists again.
  const actions = createPullActions(api, repoName, async () => {
    await Promise.all([props.reload(), props.work.refreshAfterChange()]);
  });
  const [method, setMethod] = createSignal<MergeMethod | undefined>();
  // What the dialog showed when it opened: kept while it is open, though the pull request reads
  // again and is merged by then.
  const [batch, setBatch] = createSignal<{ pulls: PullEntry[]; method: MergeMethod } | undefined>();

  const one = (): PullEntry => ({ pull: props.detail.pull_request, detail: props.detail });
  const state = () => props.detail.pull_request.state;
  const readyWhy = (): Blocker | undefined => readyBlock([one()], repoName);
  const copilotWhy = (): Blocker | undefined => copilotBlock(one(), repoName);
  const reviewing = () => props.work.copilotReviewing(props.detail.pull_request);
  const askCopilot = () => {
    const shown = props.detail;
    void actions.askCopilot(shown.pull_request, () => props.work.startCopilotWait(shown));
  };
  const mergeWhy = (): Blocker | undefined =>
    changesBlock([one()], repoName) ?? mergeBlock([one()], repoName);
  const allowed = createMemo(() => allowedMethods([one()]));
  const chosen = () => {
    const wanted = method();
    return wanted !== undefined && allowed().includes(wanted) ? wanted : defaultMethod(allowed());
  };

  const open = async () => {
    // Read again first: the dialog opens only if the pull request can still be merged.
    const fresh = await props.reload();
    if (fresh === undefined) return;
    const now: PullEntry = { pull: fresh.pull_request, detail: fresh };
    if (
      fresh.pull_request.state !== "open" ||
      changesBlock([now], repoName) !== undefined ||
      mergeBlock([now], repoName) !== undefined
    ) {
      return;
    }
    const allowedNow = allowedMethods([now]);
    const wanted = method();
    setBatch({
      pulls: [now],
      method:
        wanted !== undefined && allowedNow.includes(wanted) ? wanted : defaultMethod(allowedNow),
    });
  };

  /** A button that cannot be used says why: as its tooltip, and in words under the buttons. */
  const gated = (why: Blocker | undefined, button: () => ReturnType<typeof Button>) => (
    <Show when={why} fallback={button()}>
      {(reason) => <Tooltip text={reason().text}>{button()}</Tooltip>}
    </Show>
  );

  return (
    <>
      <section
        aria-label="Pull request actions"
        class={["flex flex-wrap items-center gap-2", props.phone ? "order-8 w-full" : undefined]}
      >
        <Show when={state() === "draft"}>
          {gated(readyWhy(), () => (
            <Button
              look="github"
              disabled={actions.busy() || readyWhy() !== undefined}
              onClick={() => void actions.markReady([props.detail.pull_request])}
            >
              {actions.busy() ? "Marking ready…" : "Mark ready"}
            </Button>
          ))}
        </Show>
        {gated(copilotWhy(), () => (
          <Button
            look="github"
            disabled={actions.busy() || copilotWhy() !== undefined || reviewing()}
            onClick={askCopilot}
          >
            <Show when={reviewing()} fallback="Copilot review">
              <Icon name="refreshUsage" class="animate-spin motion-reduce:animate-none" />
              Copilot reviewing…
            </Show>
          </Button>
        ))}
        <Show when={state() === "open"}>
          <div class="flex flex-wrap gap-2" role="group" aria-label="Merge method">
            <For each={allowed()}>
              {(each) => (
                <Button look="github" selected={chosen() === each} onClick={() => setMethod(each)}>
                  {METHOD_LABEL[each]}
                </Button>
              )}
            </For>
          </div>
          {gated(mergeWhy(), () => (
            <Button
              look="github"
              variant="primary"
              disabled={actions.busy() || mergeWhy() !== undefined}
              onClick={() => void open()}
            >
              Merge
            </Button>
          ))}
        </Show>
      </section>
      <Show
        when={
          (state() === "draft" ? readyWhy() : state() === "open" ? mergeWhy() : copilotWhy())?.text
        }
      >
        {(text) => <p class="order-9 m-0 basis-full text-small text-muted">{text()}</p>}
      </Show>
      <Show when={batch() === undefined ? actions.problem() : undefined}>
        {(text) => (
          <p role="alert" class="order-9 m-0 basis-full text-small whitespace-pre-line text-error">
            {text()}
          </p>
        )}
      </Show>
      <MergeDialog
        open={batch() !== undefined}
        actions={actions}
        pulls={batch()?.pulls ?? []}
        method={batch()?.method ?? chosen()}
        onClose={() => {
          setBatch(undefined);
          actions.clearProgress();
        }}
      />
    </>
  );
}
