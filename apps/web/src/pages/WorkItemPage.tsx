import { PullRequestAfterMerge } from "../components/AfterMergeOffer";
import { useParams } from "@solidjs/router";
import type { JSX } from "@solidjs/web";
import {
  createEffect,
  createMemo,
  createSignal,
  For,
  Match,
  onSettled,
  Show,
  Switch,
  useContext,
} from "solid-js";
import { Badge } from "../components/Badge";
import { Icon } from "../components/Icon";
import { ImpactReports } from "../components/ImpactReports";
import { Markdown } from "../components/Markdown";
import { issueStateLook, pullStateLook, StateBadge } from "../components/WorkState";
import { Lines } from "../components/Lines";
import {
  CommentForm,
  IssueActions,
  PullRequestActions,
  ReviewerForm,
} from "../components/WorkActions";
import { WorkPanel } from "../components/WorkPanel";
import { loadFailure, PageLoadFailure } from "../components/PageLoadFailure";
import { Updated } from "../components/WorkRows";
import { ItemSessionLinks } from "../components/WorkLinking";
import type { CiCheck } from "@calin/client/gen/CiCheck";
import type { IssueDetail } from "@calin/client/gen/IssueDetail";
import type { LinkedSession } from "@calin/client/gen/LinkedSession";
import type { PullRequestDetail } from "@calin/client/gen/PullRequestDetail";
import type { Session } from "@calin/client/gen/Session";
import type { WorkLink } from "@calin/client/gen/WorkLink";
import type { WorkComment } from "@calin/client/gen/WorkComment";
import { checksAndReviewLooks, pullRequestHref } from "../lib/delivery";
import { errorMessage } from "../lib/errors";
import { absoluteTime, relativeTime } from "../lib/format";
import { itemNumber, runLook, workPath, workReviewLook } from "../lib/work";
import { type AppState, AppContext } from "../state/app";

/** One issue or pull request, as the page shows it. */
type Item =
  | { kind: "pull"; detail: PullRequestDetail }
  | { kind: "issue"; detail: IssueDetail; links: WorkLink[] };

type Load =
  | { status: "loading" }
  | { status: "ready"; item: Item }
  | { status: "error"; message: string };

async function fetchItem(
  app: AppState,
  repoId: string,
  kind: string,
  number: number,
): Promise<Item> {
  if (kind === "pull") {
    return { kind, detail: await app.work.getPullRequest(repoId, number) };
  }
  const [detail, links] = await Promise.all([
    app.getIssue(repoId, number),
    app.work.listLinks({ repo: repoId, kind: "issue", number }),
  ]);
  return { kind: "issue", detail, links };
}

/**
 * An issue's linked sessions, named from the sessions list. Read where it is shown: on a fresh
 * load the list may arrive after the issue.
 */
function linkedSessions(links: readonly WorkLink[], sessions: readonly Session[]): LinkedSession[] {
  const titles = new Map(sessions.map((session) => [session.id, session]));
  return links.flatMap((link): LinkedSession[] => {
    const session = titles.get(link.session_id);
    return session
      ? [
          {
            session_id: link.session_id,
            title: session.title,
            status: session.status,
            origin: link.origin,
          },
        ]
      : [];
  });
}

function When(props: { at: number; now: number }) {
  return (
    <time datetime={new Date(props.at).toISOString()} title={absoluteTime(props.at)}>
      {relativeTime(props.at, props.now)}
    </time>
  );
}

/** A comment from GitHub: outside input, read by the same renderer as the agents' text. */
function Comment(props: { comment: WorkComment; now: number }) {
  return (
    <li class="flex flex-col gap-1 px-3 py-3">
      <p class="text-xs text-muted">
        <span class="font-medium text-fg">{props.comment.author ?? "someone"}</span>{" "}
        <When at={props.comment.created_at} now={props.now} />
      </p>
      <div class="text-sm">
        <Markdown text={props.comment.body} />
      </div>
    </li>
  );
}

function Comments(props: { comments: readonly WorkComment[]; now: number; form: JSX.Element }) {
  return (
    <WorkPanel
      title="Comments"
      count={String(props.comments.length)}
      part="comments"
      flush
      footer={props.form}
    >
      <Show
        when={props.comments.length > 0}
        fallback={<p class="px-3 py-3 text-sm text-muted">No comments yet.</p>}
      >
        <ul class="flex flex-col divide-y divide-line">
          <For each={props.comments}>
            {(comment) => <Comment comment={comment} now={props.now} />}
          </For>
        </ul>
      </Show>
    </WorkPanel>
  );
}

function Body(props: { text: string }) {
  return (
    <WorkPanel title="Description" part="description">
      <div class="text-sm">
        <Show when={props.text.trim() !== ""} fallback={<p class="text-muted">No description.</p>}>
          <Markdown text={props.text} />
        </Show>
      </div>
    </WorkPanel>
  );
}

/** "1 failing, 2 passing": the checks in a few words, worst first. */
function checksSummary(checks: readonly CiCheck[]): string {
  const counts = new Map<string, number>();
  for (const check of checks) {
    const label = runLook(check.state).label.toLowerCase();
    counts.set(label, (counts.get(label) ?? 0) + 1);
  }
  return [...counts].map(([label, count]) => `${count} ${label}`).join(", ");
}

function Checks(props: { checks: readonly CiCheck[] }) {
  return (
    <WorkPanel title="Checks" count={checksSummary(props.checks)} part="checks-panel" flush>
      <Show
        when={props.checks.length > 0}
        fallback={<p class="px-3 py-3 text-sm text-muted">No checks reported.</p>}
      >
        <ul class="flex flex-col divide-y divide-line text-sm" data-part="checks">
          <For each={props.checks}>
            {(check) => (
              <li class="flex min-h-11 flex-wrap items-center gap-x-3 gap-y-1 px-3 py-1.5 lg:min-h-10">
                <Badge look={runLook(check.state)} pulse={check.state === "in_progress"} />
                <span class="min-w-0 flex-1 font-mono text-xs wrap-anywhere">
                  {check.workflow ? `${check.workflow} › ${check.name}` : check.name}
                </span>
                <Show when={check.url && pullRequestHref(check.url)}>
                  {(href) => (
                    <a
                      href={href()}
                      target="_blank"
                      rel="noopener noreferrer"
                      class="inline-flex min-h-11 items-center gap-1 text-xs text-accent lg:min-h-0"
                      aria-label={`Details of ${check.name} (opens in a new tab)`}
                    >
                      Details
                      <Icon name="external" class="size-3" />
                    </a>
                  )}
                </Show>
              </li>
            )}
          </For>
        </ul>
      </Show>
    </WorkPanel>
  );
}

function Reviews(props: { detail: PullRequestDetail; now: number; form: JSX.Element }) {
  return (
    <WorkPanel
      title="Reviews"
      count={String(props.detail.reviews.length)}
      part="reviews"
      flush
      footer={props.form}
    >
      <Show when={props.detail.review_requests.length > 0}>
        <p class="border-b border-line px-3 py-2 text-sm text-muted">
          Asked to review: {props.detail.review_requests.join(", ")}
        </p>
      </Show>
      <Show
        when={props.detail.reviews.length > 0}
        fallback={<p class="px-3 py-3 text-sm text-muted">No reviews yet.</p>}
      >
        <ul class="flex flex-col divide-y divide-line">
          <For each={props.detail.reviews}>
            {(review) => (
              <li class="flex flex-col gap-1 px-3 py-3">
                <p class="flex flex-wrap items-center gap-2 text-xs text-muted">
                  <span class="font-medium text-fg">{review.author ?? "someone"}</span>
                  <Badge look={workReviewLook(review.state)} />
                  <Show when={review.submitted_at}>
                    {(at) => <When at={at()} now={props.now} />}
                  </Show>
                </p>
                <Show when={review.body.trim() !== ""}>
                  <div class="text-sm">
                    <Markdown text={review.body} />
                  </div>
                </Show>
              </li>
            )}
          </For>
        </ul>
      </Show>
    </WorkPanel>
  );
}

function Files(props: { detail: PullRequestDetail }) {
  return (
    <WorkPanel
      title="Files"
      count={`${props.detail.files.length} · +${props.detail.additions} −${props.detail.deletions}`}
      part="files"
      flush
    >
      <ul class="flex flex-col divide-y divide-line text-xs">
        <For each={props.detail.files}>
          {(file) => (
            <li class="flex gap-3 px-3 py-1.5 font-mono">
              <span class="min-w-0 flex-1 wrap-anywhere">{file.path}</span>
              <Lines added={file.additions} removed={file.deletions} />
            </li>
          )}
        </For>
      </ul>
    </WorkPanel>
  );
}

const open = (detail: PullRequestDetail) =>
  detail.pull_request.state === "open" || detail.pull_request.state === "draft";

function PullRequestBody(props: { detail: PullRequestDetail; now: number; onDone: () => void }) {
  return (
    <>
      <Body text={props.detail.body} />
      <Checks checks={props.detail.checks} />
      <Reviews
        detail={props.detail}
        now={props.now}
        form={
          <Show when={open(props.detail)}>
            <ReviewerForm detail={props.detail} onDone={props.onDone} />
          </Show>
        }
      />
      <Files detail={props.detail} />
      <ImpactReports detail={props.detail} />
      <Comments
        comments={props.detail.comments}
        now={props.now}
        form={
          <CommentForm
            repoId={props.detail.pull_request.repo_id}
            kind="pull_request"
            number={props.detail.pull_request.number}
            onDone={props.onDone}
          />
        }
      />
    </>
  );
}

/**
 * The item the address names, read again when the address or `attempt` changes; an answer to
 * an address the page has left is dropped.
 */
function createItemLoad(
  app: AppState,
  params: { repo: string; kind: string; number: string },
  attempt: () => number,
) {
  const [load, setLoad] = createSignal<Load>({ status: "loading" });
  let asked = 0;
  createEffect(
    () => [params.repo, params.kind, params.number, attempt()] as const,
    ([repoId, kind, text]) => {
      asked += 1;
      const mine = asked;
      const number = itemNumber(text);
      if (number === undefined || (kind !== "pull" && kind !== "issue")) {
        setLoad({ status: "error", message: "This address names no issue or pull request." });
        return;
      }
      setLoad({ status: "loading" });
      fetchItem(app, repoId, kind, number).then(
        (item) => mine === asked && setLoad({ status: "ready", item }),
        (reason: unknown) =>
          mine === asked && setLoad({ status: "error", message: errorMessage(reason) }),
      );
    },
  );
  return load;
}

/** `/work/:repo/:kind/:number`: one issue or pull request in full, with its sessions. */
export default function WorkItemPage() {
  const app = useContext(AppContext);
  const params = useParams<{ repo: string; kind: string; number: string }>();
  const [attempt, setAttempt] = createSignal(0);
  const load = createItemLoad(app, params, attempt);

  onSettled(() => app.loadRepos());

  const item = createMemo(() => {
    const now = load();
    return now.status === "ready" ? now.item : undefined;
  });
  const repoName = () => {
    const registry = app.repos();
    const found =
      registry.status === "ready"
        ? registry.repos.find((one) => one.id === params.repo)
        : undefined;
    return found?.name ?? params.repo;
  };
  const backTab = () => (params.kind === "issue" ? "issues" : "pulls");

  return (
    <section class="min-h-0 flex-1 overflow-y-auto overscroll-contain">
      <div class="mx-auto flex w-full max-w-5xl flex-col gap-4 px-3 py-3 lg:px-6 lg:py-8">
        <a
          href={workPath(backTab(), params.repo)}
          class="inline-flex min-h-11 items-center gap-1 self-start text-sm text-muted hover:text-fg lg:min-h-0"
        >
          <span aria-hidden="true">←</span> Work in {repoName()}
        </a>
        <Switch>
          <Match when={loadFailure(load())}>
            {(message) => (
              <PageLoadFailure
                what="This item"
                message={message()}
                onRetry={() => setAttempt((n) => n + 1)}
              />
            )}
          </Match>
          <Match when={load().status === "loading"}>
            <p class="text-sm text-muted">Asking GitHub…</p>
          </Match>
          <Match when={item()}>
            {(shown) => (
              <ItemView
                item={shown()}
                repo={repoName()}
                repoId={params.repo}
                now={app.now()}
                onDone={() => setAttempt((n) => n + 1)}
              />
            )}
          </Match>
        </Switch>
      </div>
    </section>
  );
}

function ItemView(props: {
  item: Item;
  repo: string;
  repoId: string;
  now: number;
  onDone: () => void;
}) {
  const app = useContext(AppContext);
  const head = createMemo(() => {
    const item = props.item;
    if (item.kind === "pull") {
      const pull = item.detail.pull_request;
      return {
        what: "Pull request",
        state: pullStateLook(pull.state),
        number: pull.number,
        title: pull.title,
        url: pull.url,
        author: pull.author,
        updatedAt: pull.updated_at,
        looks: checksAndReviewLooks(pull),
        sessions: pull.sessions,
        branch: pull.branch,
        base: pull.base,
      };
    }
    const issue = item.detail.issue;
    return {
      what: "Issue",
      state: issueStateLook(issue),
      number: issue.number,
      title: issue.title,
      url: issue.url,
      author: issue.author,
      updatedAt: issue.updated_at,
      looks: [],
      sessions: linkedSessions(item.links, app.sessions()),
      branch: null,
      base: null,
    };
  });
  const itemRef = () => ({
    repo_id: props.repoId,
    kind: props.item.kind === "pull" ? ("pull_request" as const) : ("issue" as const),
    number: head().number,
  });
  return (
    <article class="flex flex-col gap-4" aria-label={`${head().what} #${head().number}`}>
      <header class="flex flex-col gap-3 border-b border-line pb-4">
        <p class="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted">
          <Icon name={props.item.kind === "pull" ? "pullRequest" : "issue"} class="size-3.5" />
          <span>
            {head().what} in <span class="font-medium text-fg">{props.repo}</span>
          </span>
          <Show when={pullRequestHref(head().url)}>
            {(href) => (
              <a
                href={href()}
                target="_blank"
                rel="noopener noreferrer"
                class="ml-auto inline-flex min-h-11 items-center gap-1 text-accent lg:min-h-0"
              >
                Open on GitHub
                <Icon name="external" class="size-3.5" />
              </a>
            )}
          </Show>
        </p>
        <h1 class="text-xl font-semibold wrap-break-word">
          <span class="font-mono font-normal text-muted">#{head().number}</span> {head().title}
        </h1>
        <div class="flex flex-wrap items-center gap-x-3 gap-y-1.5 text-xs text-muted">
          <span class="flex flex-wrap items-center gap-1.5">
            <StateBadge look={head().state} />
            <For each={head().looks}>{(look) => <Badge look={look} />}</For>
          </span>
          <Show when={head().branch}>
            {(branch) => (
              <span class="inline-flex min-w-0 items-center gap-1 font-mono">
                <Icon name="branch" class="size-3.5 shrink-0" />
                <span class="truncate">{branch()}</span>
                <Show when={head().base}>
                  {(base) => (
                    <>
                      <span aria-hidden="true">→</span>
                      <span class="sr-only">into</span>
                      <span>{base()}</span>
                    </>
                  )}
                </Show>
              </span>
            )}
          </Show>
          <span>
            <Show when={head().author}>{(author) => <>{author()} · </>}</Show>
            <Updated at={head().updatedAt} now={props.now} />
          </span>
        </div>
        <Switch>
          <Match when={props.item.kind === "pull" && props.item.detail}>
            {(detail) => (
              <>
                <PullRequestActions
                  detail={detail() as PullRequestDetail}
                  repo={props.repo}
                  onDone={props.onDone}
                />
                <PullRequestAfterMerge detail={detail() as PullRequestDetail} />
              </>
            )}
          </Match>
          <Match when={props.item.kind === "issue" && (props.item.detail as IssueDetail)}>
            {(detail) => (
              <IssueActions detail={detail()} repoId={props.repoId} onDone={props.onDone} />
            )}
          </Match>
        </Switch>
      </header>
      <div class="grid gap-4 lg:grid-cols-[minmax(0,1fr)_18rem] lg:items-start">
        <aside class="flex min-w-0 flex-col gap-4 lg:sticky lg:top-4 lg:col-start-2 lg:row-start-1">
          <WorkPanel title="Sessions" count={String(head().sessions.length)} part="sessions-panel">
            <ItemSessionLinks
              item={itemRef()}
              sessions={head().sessions}
              onChanged={props.onDone}
            />
          </WorkPanel>
        </aside>
        <div class="flex min-w-0 flex-col gap-4 lg:col-start-1 lg:row-start-1">
          <Switch>
            <Match when={props.item.kind === "pull" && props.item.detail}>
              {(detail) => (
                <PullRequestBody
                  detail={detail() as PullRequestDetail}
                  now={props.now}
                  onDone={props.onDone}
                />
              )}
            </Match>
            <Match when={props.item.kind === "issue" && (props.item.detail as IssueDetail)}>
              {(detail) => (
                <>
                  <Body text={detail().body} />
                  <Comments
                    comments={detail().comments}
                    now={props.now}
                    form={
                      <CommentForm
                        repoId={props.repoId}
                        kind="issue"
                        number={detail().issue.number}
                        onDone={props.onDone}
                      />
                    }
                  />
                </>
              )}
            </Match>
          </Switch>
        </div>
      </div>
    </article>
  );
}
