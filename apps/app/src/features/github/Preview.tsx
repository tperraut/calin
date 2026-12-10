import type { IssueDetail } from "@calin/client/gen/IssueDetail";
import type { IssueState } from "@calin/client/gen/IssueState";
import type { PullRequestState } from "@calin/client/gen/PullRequestState";
import type { PullRequestDetail } from "@calin/client/gen/PullRequestDetail";
import type { WorkComment } from "@calin/client/gen/WorkComment";
import { createEffect, createMemo, createSignal, For, Show, useContext } from "solid-js";
import { href } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { createDraft } from "../../app/drafts";
import { messageOf } from "../../app/errors";
import { panelStyle } from "../../app/panels";
import { Button } from "../../ui/Button";
import { Chip } from "../../ui/Chip";
import { Failure } from "../../ui/Failure";
import { IconButton } from "../../ui/IconButton";
import { StateChip, RepoName } from "./Chips";
import { StartButton } from "./IssuesList";
import { Markdown } from "../flow/Markdown";
import {
  RUN_LOOK,
  agoOf,
  checksSignature,
  failedRunsOf,
  githubMarkdown,
  parsePreview,
  safeUrl,
} from "./model";
import { PullRequestActions } from "./PullRequestActions";
import { SendCi } from "./SendCi";
import type { WorkStore } from "./work";

/** How often the open pull request is read again while a re-run is awaited. */
export const RERUN_POLL_MS = 5_000;

/**
 * A message card: who wrote it in a header band, then what, read as Markdown the way GitHub
 * shows it. The text is outside input: the reader never makes HTML, and loads nothing.
 */
function Message(props: { who: string; children: string }) {
  return (
    <div class="overflow-hidden rounded-box border border-line bg-card">
      <div class="border-b border-line bg-panel px-4 py-2 text-small font-medium text-muted">
        {props.who}
      </div>
      <div class="px-4 py-3">
        <Markdown text={githubMarkdown(props.children)} look="document" />
      </div>
    </div>
  );
}

const authored = (comment: WorkComment): string =>
  `${comment.author ?? "someone"} · ${agoOf(comment.created_at)}`;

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
  openUrl?: string;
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
          <div class="flex flex-wrap justify-end gap-2">
            <Show when={props.openUrl}>
              {(url) => (
                <Button href={url()} external>
                  Open on GitHub
                </Button>
              )}
            </Show>
            {comment()}
          </div>
        </Show>
      </div>
      <Show when={props.phone}>{comment()}</Show>
    </>
  );
}

/** What the header and the body show, whichever kind is open. */
type Shown = {
  title: string;
  number: number;
  state: PullRequestState | IssueState;
  repo: string;
  who: string;
  body: string;
  comments: readonly WorkComment[];
  url: string | undefined;
};

/**
 * An issue or a pull request in full, beside the list (a drawer on the desk) or instead of it
 * (a full page on a phone): title, state, repo, body, comments, a box to comment, and what can
 * be done: start a task from an issue, see the checks of a pull request and run them again.
 */
export function Preview(props: {
  list: "issues" | "pulls";
  param: string;
  work: WorkStore;
  phone: boolean;
  /**
   * Drawn inside something that frames it already (the full-size dialog over a task): no side
   * panel of its own and no Close button. The GitHub page's panel is the default.
   */
  embedded?: boolean;
}) {
  const { api, ui } = useContext(AppDataContext);
  const ref = () => parsePreview(props.param);
  const framed = () => !props.phone && props.embedded !== true;
  // The catalog id of the repo `?preview=` names: known once the lists are read.
  const repoId = createMemo(() => {
    const named = ref();
    const items = props.list === "pulls" ? props.work.pulls() : props.work.issues();
    if (named === undefined || items === undefined) return undefined;
    const found = items.find((item) => props.work.repoKey(item) === named.repoKey);
    return found?.repo_id ?? named.repoKey;
  });
  const [pull, setPull] = createSignal<PullRequestDetail | undefined>();
  const [issue, setIssue] = createSignal<IssueDetail | undefined>();
  const [loadError, setLoadError] = createSignal<string | undefined>();
  let generation = 0;

  /**
   * Whether the checks are no longer what they were when Re-run CI was asked (`wait`): the checks
   * differ, or the runs that failed are not failing any more (a run starts again before its
   * checks are listed again).
   */
  const checksChanged = async (wait: string, detail: PullRequestDetail): Promise<boolean> => {
    if (wait !== checksSignature(detail.checks)) return true;
    try {
      const pull = detail.pull_request;
      const runs = await api.listWorkRuns({ repo: pull.repo_id });
      return failedRunsOf(runs.items, pull).length === 0;
    } catch {
      return false;
    }
  };

  /** What is asked for now: read in a tracking scope, then handed to `load`. */
  const target = () => ({ list: props.list, named: ref(), repo: repoId() });

  /** Reads what is asked for; resolves to the pull request when it is one and the read went through. */
  const load = async (asked: ReturnType<typeof target>): Promise<PullRequestDetail | undefined> => {
    const { list, named, repo } = asked;
    if (named === undefined || repo === undefined) return undefined;
    const mine = ++generation;
    let read: PullRequestDetail | undefined;
    try {
      if (list === "pulls") {
        const detail = await api.getPullRequest(repo, named.number);
        if (mine !== generation) return undefined;
        setPull(detail);
        read = detail;
        // The checks changed since Re-run CI was asked: the wait is over.
        const wait = props.work.rerunAskedAt(repo, named.number);
        if (wait !== undefined && (await checksChanged(wait, detail))) {
          props.work.setRerunAsked(repo, named.number, undefined);
          void props.work.refresh();
        }
      } else {
        const detail = await api.getIssue(repo, named.number);
        if (mine !== generation) return undefined;
        setIssue(detail);
      }
      setLoadError(undefined);
    } catch (problem) {
      if (mine === generation) setLoadError(messageOf(problem));
    }
    return read;
  };
  createEffect(target, (asked) => {
    setPull(undefined);
    setIssue(undefined);
    setLoadError(undefined);
    void load(asked);
  });
  // While a re-run is awaited, read the pull request again until its checks change.
  createEffect(
    () => {
      const repo = repoId();
      const named = ref();
      return repo === undefined || named === undefined
        ? undefined
        : props.work.rerunAskedAt(repo, named.number);
    },
    (waiting) => {
      if (waiting === undefined) return;
      const timer = setInterval(() => void load(target()), RERUN_POLL_MS);
      return () => clearInterval(timer);
    },
  );

  const comment = async (text: string): Promise<void> => {
    const repo = repoId();
    const named = ref();
    if (repo === undefined || named === undefined) return;
    const kind = props.list === "pulls" ? "pull_request" : "issue";
    await api.commentWork(repo, kind, named.number, text);
    await load(target());
  };

  const shown = (): Shown | undefined => {
    const detail = pull();
    if (detail !== undefined) {
      const one = detail.pull_request;
      return {
        title: one.title,
        number: one.number,
        state: one.state,
        repo: props.work.repoName(one),
        who: `Pull request · opened by ${one.author ?? "someone"}`,
        body: detail.body,
        comments: detail.comments,
        url: safeUrl(one.url),
      };
    }
    const found = issue();
    if (found === undefined) return undefined;
    return {
      title: found.issue.title,
      number: found.issue.number,
      state: found.issue.state,
      repo: props.work.repoName({ repo_id: repoId() ?? "" }),
      who: `Issue · opened by ${found.issue.author ?? "someone"}`,
      body: found.body,
      comments: found.comments,
      url: safeUrl(found.issue.url),
    };
  };

  const waiting = () => (
    <Show
      when={loadError()}
      fallback={
        <p class="m-0 text-muted">{ref() === undefined ? "Nothing to preview." : "Loading…"}</p>
      }
    >
      {(text) => (
        <p role="alert" class="m-0 text-error">
          {text()}
        </p>
      )}
    </Show>
  );

  return (
    <aside
      aria-label="Preview"
      // As wide as the user dragged it (see `PanelSplitter`); the GitHub page lays it over the tables.
      class={
        framed()
          ? "flex flex-none flex-col overflow-y-auto border-l border-line bg-panel"
          : "flex flex-col"
      }
      style={framed() ? panelStyle(ui.panelWidth("preview"), "preview") : undefined}
    >
      <div class="flex items-start gap-2 border-b border-line px-4 py-3">
        <div class="min-w-0 flex-1">
          <Show when={shown()} fallback={<div class="font-semibold">Preview</div>}>
            {(one) => (
              <>
                <div class="font-semibold">
                  {one().title} <span class="font-normal text-muted">#{one().number}</span>
                </div>
                <div class="mt-2 flex flex-wrap items-center gap-2">
                  <StateChip state={one().state} />
                  <Chip>
                    <RepoName name={one().repo} />
                  </Chip>
                </div>
              </>
            )}
          </Show>
        </div>
        <Show when={framed()}>
          <IconButton
            variant="boxed"
            icon="fullSize"
            label="Open at full size"
            href={href({ view: "github", list: props.list, preview: props.param, full: true })}
          />
          <Button href={href({ view: "github", list: props.list })}>Close</Button>
        </Show>
      </div>
      <div class="flex flex-col gap-3 p-4">
        <Show when={shown()} fallback={waiting()}>
          {(one) => (
            <>
              <Message who={one().who}>
                {one().body === "" ? "No description." : one().body}
              </Message>
              <Show when={issue()}>
                {(found) => (
                  <div>
                    <StartButton issue={found().issue} hasTask={false} long />
                  </div>
                )}
              </Show>
              <Show when={pull()}>
                {(detail) => (
                  <PullRequestActions
                    detail={detail()}
                    work={props.work}
                    phone={props.phone}
                    reload={() => load(target())}
                  />
                )}
              </Show>
              <Show when={pull()}>
                {(detail) => (
                  <Checks
                    detail={detail()}
                    work={props.work}
                    phone={props.phone}
                    onAsked={() => void load(target())}
                  />
                )}
              </Show>
              <For each={one().comments}>
                {(entry) => <Message who={authored(entry)}>{entry.body}</Message>}
              </For>
              <CommentBox
                draftKey={`comment:${props.list}:${repoId() ?? ""}:${ref()?.repoKey ?? ""}:${ref()?.number ?? ""}`}
                onPost={comment}
                openUrl={one().url}
                phone={props.phone}
              />
            </>
          )}
        </Show>
      </div>
    </aside>
  );
}
