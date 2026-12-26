import type { PullRequestDetail } from "@calin/client/gen/PullRequestDetail";
import type { ReviewThread } from "@calin/client/gen/ReviewThread";
import type { WorkComment } from "@calin/client/gen/WorkComment";
import type { WorkReview } from "@calin/client/gen/WorkReview";
import type { JSX } from "@solidjs/web";
import { createSignal, For, Show, untrack, useContext } from "solid-js";
import { href } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { createDraft } from "../../app/drafts";
import { messageOf } from "../../app/errors";
import { panelStyle } from "../../app/panels";
import { ariaBool } from "../../ui/aria";
import { Button } from "../../ui/Button";
import { Chip } from "../../ui/Chip";
import { Failure } from "../../ui/Failure";
import { IconButton } from "../../ui/IconButton";
import { FoldArrow } from "../../ui/Section";
import { StartButton } from "./IssuesList";
import { Markdown } from "../flow/Markdown";
import { PullMarkdown } from "./PullMarkdown";
import {
  RUN_LOOK,
  WORK_REVIEW_LOOK,
  agoOf,
  checksSignature,
  failedRunsOf,
  githubMarkdown,
  personOf,
  safeUrl,
} from "./model";
import { FilesChanged } from "./FilesChanged";
import { PreviewActions, PreviewTabs, PreviewTitle, PullActions } from "./PreviewHeader";
import { createPreviewModel, RERUN_POLL_MS, type PreviewModel } from "./previewModel";
import { SendCi } from "./SendCi";
import type { WorkStore } from "./work";

export { RERUN_POLL_MS };

const commentKey = (comment: WorkComment) =>
  comment.url ?? `${comment.author}:${comment.created_at}:${comment.body}`;
const threadKey = (thread: ReviewThread) =>
  thread.comments[0]?.url ??
  `${thread.review_id}:${thread.path}:${thread.line}:${thread.comments[0]?.created_at}`;

function Message(props: { who: JSX.Element; pull: boolean; children: string }) {
  return (
    <div class="overflow-hidden rounded-box border border-line bg-card">
      <div class="border-b border-line bg-panel px-4 py-2 text-small font-medium text-muted">
        {props.who}
      </div>
      <div class="px-4 py-3">
        <Show
          when={props.pull}
          fallback={<Markdown text={githubMarkdown(props.children)} look="document" />}
        >
          <PullMarkdown text={props.children} />
        </Show>
      </div>
    </div>
  );
}

const authored = (comment: WorkComment): string =>
  `${personOf(comment.author)} · ${agoOf(comment.created_at)}`;

/** One review's header: who, what they decided and when. */
function ReviewHeader(props: { review: WorkReview }) {
  const look = () => WORK_REVIEW_LOOK[props.review.state];
  return (
    <>
      {personOf(props.review.author)} · <span style={{ color: look().color }}>{look().label}</span>
      {props.review.submitted_at === null ? "" : ` · ${agoOf(props.review.submitted_at)}`}
    </>
  );
}

/** A conversation on lines of the diff. Resolved and outdated ones start folded. */
function Thread(props: { thread: ReviewThread }) {
  const [open, setOpen] = createSignal(
    untrack(() => !props.thread.resolved && !props.thread.outdated),
  );
  return (
    <div class="overflow-hidden rounded-box border border-line bg-card">
      <button
        type="button"
        aria-expanded={ariaBool(open())}
        class="flex min-h-11 w-full items-center gap-2 px-4 py-2 text-left desk:min-h-0"
        onClick={() => setOpen(!open())}
      >
        <span class="min-w-0 flex-1 font-code text-mono wrap-anywhere">
          {props.thread.path}
          {props.thread.line === null ? "" : `:${props.thread.line}`}
        </span>
        <Show when={props.thread.resolved}>
          <Chip>Resolved</Chip>
        </Show>
        <Show when={props.thread.outdated}>
          <Chip>Outdated</Chip>
        </Show>
        <FoldArrow open={open()} />
      </button>
      <Show when={open()}>
        <div class="flex flex-col gap-3 border-t border-line p-3">
          <For each={props.thread.comments} keyed={commentKey}>
            {(comment) => (
              <Message pull who={authored(comment())}>
                {comment().body}
              </Message>
            )}
          </For>
        </div>
      </Show>
    </div>
  );
}

/**
 * The reviews of a pull request: who was asked, each review with its verdict and the threads it
 * opened, then the threads that name no review shown. Nothing when there is none of them.
 */
function Reviews(props: { detail: PullRequestDetail }) {
  const requested = () => props.detail.review_requests.map(personOf);
  const threads = () => props.detail.review_threads ?? [];
  const known = () => new Set(props.detail.reviews.flatMap((review) => review.id ?? []));
  const strays = () =>
    threads().filter((thread) => thread.review_id === undefined || !known().has(thread.review_id));
  return (
    <Show
      when={
        requested().length > 0 ||
        props.detail.reviews.length > 0 ||
        threads().length > 0 ||
        props.detail.review_threads_problem !== undefined
      }
    >
      <section aria-label="Reviews" class="flex flex-col gap-3">
        <h3 class="m-0 text-caption uppercase text-muted">Reviews</h3>
        <Show when={requested().length > 0}>
          <p class="m-0 text-small text-muted">Asked: {requested().join(", ")}</p>
        </Show>
        <For
          each={props.detail.reviews}
          keyed={(review) => review.id ?? `${review.author}:${review.submitted_at}`}
        >
          {(review) => (
            <>
              <Show
                when={review().body.trim() !== ""}
                fallback={
                  <p class="m-0 text-small text-muted">
                    <ReviewHeader review={review()} />
                  </p>
                }
              >
                <Message pull who={<ReviewHeader review={review()} />}>
                  {review().body}
                </Message>
              </Show>
              <For
                each={threads().filter(
                  (thread) => review().id !== undefined && thread.review_id === review().id,
                )}
                keyed={threadKey}
              >
                {(thread) => <Thread thread={thread()} />}
              </For>
            </>
          )}
        </For>
        <For each={strays()} keyed={threadKey}>
          {(thread) => <Thread thread={thread()} />}
        </For>
        <Show when={props.detail.review_threads_problem}>
          {(text) => <p class="m-0 text-small text-muted">{text()}</p>}
        </Show>
      </section>
    </Show>
  );
}

/** The checks of a pull request, and the button that runs the failed ones again. */
function Checks(props: {
  detail: PullRequestDetail;
  work: WorkStore;
  onAsked: () => void;
  /** A phone puts the button under the list, across the width. */
  phone: boolean;
}) {
  const { api } = useContext(AppDataContext);
  const pull = () => props.detail.pull_request;
  const [error, setError] = createSignal<string | undefined>();
  const [busy, setBusy] = createSignal(false);
  const asked = () => props.work.rerunAskedAt(pull().repo_id, pull().number) !== undefined;
  // CI is re-run per run, and the checks do not name theirs: the failed runs of the branch.
  const rerun = async () => {
    setBusy(true);
    setError(undefined);
    try {
      const runs = await api.listWorkRuns({ repo: pull().repo_id });
      const failed = failedRunsOf(runs.items, pull());
      if (failed.length === 0) throw new Error("GitHub lists no failed run of this branch.");
      for (const run of failed) await api.rerunFailed(run.repo_id, run.id);
      props.work.setRerunAsked(pull().repo_id, pull().number, checksSignature(props.detail.checks));
      props.onAsked();
    } catch (problem) {
      setError(messageOf(problem));
    } finally {
      setBusy(false);
    }
  };
  const canRerun = () => props.detail.checks.some((check) => check.state === "failure");
  const sendCi = () => (
    <SendCi
      repoId={pull().repo_id}
      number={pull().number}
      checks={pull().checks}
      wide={props.phone}
    />
  );
  const button = () => (
    <Show when={canRerun() || asked()}>
      <Button
        look="github"
        size={props.phone ? "normal" : "small"}
        class={props.phone ? "w-full" : undefined}
        disabled={asked() || busy()}
        onClick={() => void rerun()}
      >
        {asked() ? "Re-run asked" : "Re-run CI"}
      </Button>
    </Show>
  );
  return (
    <>
      <div class="overflow-hidden rounded-box border border-line bg-card">
        <div class="flex items-center gap-2 border-b border-line px-4 py-2">
          <span
            class={props.phone ? "flex-1 text-caption uppercase text-muted" : "flex-1 font-medium"}
          >
            Checks
          </span>
          <Show when={!props.phone}>{button()}</Show>
        </div>
        <For
          each={props.detail.checks}
          fallback={<p class="m-0 px-4 py-2 text-muted">No check reported.</p>}
        >
          {(check) => (
            <div class="flex items-center gap-2 px-4 py-2">
              <span
                aria-hidden="true"
                class="inline-block size-2 flex-none rounded-full"
                style={{ background: RUN_LOOK[check.state].color }}
              />
              <Show
                when={safeUrl(check.url)}
                fallback={<span class="flex-1 font-code text-mono">{check.name}</span>}
              >
                {(url) => (
                  <a
                    href={url()}
                    target="_blank"
                    rel="noreferrer"
                    class="flex-1 font-code text-mono"
                  >
                    {check.name}
                  </a>
                )}
              </Show>
              <span style={{ color: RUN_LOOK[check.state].color }}>
                {RUN_LOOK[check.state].label}
              </span>
            </div>
          )}
        </For>
        <Show when={error()}>
          <div class="border-t border-line px-4 py-2">
            <Failure message={error()} />
          </div>
        </Show>
        <Show when={!props.phone && pull().checks === "failing"}>
          <div class="border-t border-line px-4 py-2">{sendCi()}</div>
        </Show>
      </div>
      <Show when={props.phone}>
        {button()}
        {sendCi()}
      </Show>
    </>
  );
}

/** The box that adds a comment, posted on GitHub as the user. */
function CommentBox(props: {
  /** The draft's key: one per pull request or issue. */
  draftKey: string;
  onPost: (text: string) => Promise<void>;
  /** A phone puts the button under the box, across the width. */
  phone: boolean;
}) {
  const draft = createDraft(() => props.draftKey);
  const text = draft.text;
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal<string | undefined>();
  const post = async () => {
    const body = text().trim();
    if (body === "") return;
    setBusy(true);
    setError(undefined);
    try {
      await props.onPost(body);
      draft.clear();
    } catch (problem) {
      setError(messageOf(problem));
    } finally {
      setBusy(false);
    }
  };
  const comment = () => (
    <Button
      look="github"
      variant="primary"
      class={props.phone ? "w-full" : undefined}
      disabled={busy() || text().trim() === ""}
      onClick={() => void post()}
    >
      {busy() ? "Posting…" : "Comment"}
    </Button>
  );
  return (
    <>
      <div class="flex flex-col gap-3 rounded-box border border-line bg-card px-4 py-3 focus-within:border-accent">
        <textarea
          aria-label="Add a comment"
          rows={3}
          placeholder="Add a comment"
          class="w-full resize-none bg-transparent text-text outline-none placeholder:text-muted"
          value={text()}
          onInput={(event) => draft.set(event.currentTarget.value)}
        />
        <Failure message={error()} />
        <Show when={!props.phone}>
          <div class="flex flex-wrap justify-end gap-2">{comment()}</div>
        </Show>
      </div>
      <Show when={props.phone}>{comment()}</Show>
    </>
  );
}

/**
 * What the preview shows under its header, whichever kind is open: body, comments, a box to
 * comment, and what can be done: start a task from an issue, see the checks of a pull request
 * and run them again. The header is the caller's (`PreviewTitle`, `PreviewActions`).
 */
export function PreviewBody(props: {
  model: PreviewModel;
  list: "issues" | "pulls";
  work: WorkStore;
  phone: boolean;
}) {
  const model = () => props.model;
  const waiting = () => (
    <Show
      when={model().loadError()}
      fallback={
        <p class="m-0 text-muted">
          {model().ref() === undefined ? "Nothing to preview." : "Loading…"}
        </p>
      }
    >
      {(text) => (
        <p role="alert" class="m-0 text-error">
          {text()}
        </p>
      )}
    </Show>
  );
  const files = () => model().isPull() && model().tab() === "files";
  return (
    <div class="flex flex-col gap-3 p-4">
      <Show when={files()}>
        <FilesChanged model={model()} phone={props.phone} />
      </Show>
      <Show when={!files() && model().body()} fallback={files() ? undefined : waiting()}>
        {(one) => (
          <>
            <Show when={props.phone}>
              <div class="flex flex-wrap items-center gap-2 empty:hidden">
                <PullActions model={model()} work={props.work} phone />
              </div>
            </Show>
            <Message pull={model().isPull()} who={one().who}>
              {one().body === "" ? "No description." : one().body}
            </Message>
            <Show when={model().issue()}>
              {(found) => (
                <div>
                  <StartButton issue={found().issue} hasTask={false} long />
                </div>
              )}
            </Show>
            <Show when={model().pull()}>
              {(detail) => (
                <Checks
                  detail={detail()}
                  work={props.work}
                  phone={props.phone}
                  onAsked={() => void model().load()}
                />
              )}
            </Show>
            <Show when={model().pull()}>{(detail) => <Reviews detail={detail()} />}</Show>
            <For each={one().comments} keyed={commentKey}>
              {(entry) => (
                <Message pull={model().isPull()} who={authored(entry())}>
                  {entry().body}
                </Message>
              )}
            </For>
            <CommentBox
              draftKey={`comment:${props.list}:${model().repoId() ?? ""}:${model().ref()?.repoKey ?? ""}:${model().ref()?.number ?? ""}`}
              onPost={(text) => model().comment(text)}
              phone={props.phone}
            />
          </>
        )}
      </Show>
    </div>
  );
}

/**
 * An issue or a pull request beside the list (a drawer on the desk) or instead of it (a full
 * page on a phone). Its header stays in place while the body scrolls: title, state and repo,
 * the pull request's actions, the icon buttons (GitHub, full size, close).
 */
export function Preview(props: {
  list: "issues" | "pulls";
  param: string;
  work: WorkStore;
  phone: boolean;
}) {
  const { ui } = useContext(AppDataContext);
  const model = createPreviewModel(props);
  const framed = () => !props.phone;
  return (
    <aside
      aria-label="Preview"
      // As wide as the user dragged it (see `PanelSplitter`); the GitHub page lays it over the tables.
      class={
        framed()
          ? "flex flex-none flex-col overflow-y-auto border-l border-line bg-panel"
          : "flex flex-col"
      }
      style={framed() ? panelStyle(ui.panelSize("preview"), "preview") : undefined}
    >
      <div class="sticky top-0 z-10 border-b border-line bg-panel">
        <div class="flex flex-wrap items-center gap-2 px-4 py-3">
          <div class="min-w-32 flex-1 basis-0">
            <PreviewTitle model={model} />
          </div>
          <PreviewActions
            model={model}
            work={props.work}
            list={props.list}
            param={props.param}
            phone={props.phone}
          />
          <Show when={framed()}>
            <IconButton
              icon="fullSize"
              label="Open at full size"
              href={href({ view: "github", list: props.list, preview: props.param, full: true })}
            />
            <IconButton
              icon="close"
              label="Close"
              href={href({ view: "github", list: props.list })}
            />
          </Show>
        </div>
        <PreviewTabs model={model} />
      </div>
      <PreviewBody model={model} list={props.list} work={props.work} phone={props.phone} />
    </aside>
  );
}
