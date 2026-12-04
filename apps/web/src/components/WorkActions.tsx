import type { JSX } from "@solidjs/web";
import { useNavigate } from "@solidjs/router";
import {
  createMemo,
  createSignal,
  createUniqueId,
  For,
  onSettled,
  Show,
  untrack,
  useContext,
} from "solid-js";
import type { IssueDetail } from "@calin/client/gen/IssueDetail";
import type { MergeMethod } from "@calin/client/gen/MergeMethod";
import type { PullRequestDetail } from "@calin/client/gen/PullRequestDetail";
import type { PullRequestPreset } from "@calin/client/gen/PullRequestPreset";
import type { WorkKind } from "@calin/client/gen/WorkKind";
import { errorMessage } from "../lib/errors";
import { createMediaQuery, WIDE_QUERY } from "../lib/media";
import { createRequest, type Request } from "../lib/request";
import { onFormSubmit } from "../lib/submit";
import { preselectedMethod } from "../lib/work";
import { sessionPath } from "../panels/registry";
import { AppContext } from "../state/app";
import { Icon } from "./Icon";
import { Popover } from "./Popover";

// What the user can do to an issue or a pull request (GitHub work spec,
// section 3). Each button is one call; the page reads the item again after.

/** The server's reason under the control that failed. */
function Failure(props: { message: string | undefined }) {
  return (
    <Show when={props.message}>
      {(message) => (
        <p role="alert" class="text-xs wrap-break-word text-tone-danger">
          {message()}
        </p>
      )}
    </Show>
  );
}

/** One action of the bar: a request, what its button says, and what it says while it runs. */
type Action = { label: string; busy: string; request: Request; title?: string };

function ActionButton(props: { action: Action; primary?: boolean; wide?: boolean }) {
  return (
    <button
      type="button"
      class={[
        "btn px-3",
        { "btn-primary": props.primary === true, "w-full justify-start": props.wide === true },
      ]}
      title={props.action.title}
      disabled={props.action.request.busy()}
      onClick={() => void props.action.request.run()}
    >
      {props.action.request.busy() ? props.action.busy : props.action.label}
    </button>
  );
}

/**
 * The item's actions under its title: the one that matters most now as the page's primary
 * button, the merge dialog when it applies, then the others: in a row on a desk, behind
 * "More actions" on a phone.
 */
function ActionBar(props: {
  primary: Action | undefined;
  secondary: readonly Action[];
  /** Shown after the primary action: the merge dialog's button, which is its own popover. */
  merge?: JSX.Element;
  extra?: JSX.Element;
}) {
  const wide = createMediaQuery(WIDE_QUERY);
  const all = () => [...(props.primary ? [props.primary] : []), ...props.secondary];
  return (
    <div class="flex flex-col gap-2" data-part="actions" role="group" aria-label="Actions">
      <div class="flex flex-wrap items-center gap-2">
        <Show when={props.primary}>{(action) => <ActionButton action={action()} primary />}</Show>
        {props.merge}
        {/* A menu of one is a detour: one other action stays in the row. */}
        <Show
          when={wide() || props.secondary.length < 2}
          fallback={
            <Show when={props.secondary.length > 0}>
              <Popover
                label="More actions"
                triggerLabel="More actions"
                trigger={
                  <span class="inline-flex items-center gap-1">
                    More
                    <Icon name="chevronDown" class="size-3.5" />
                  </span>
                }
                triggerClass="btn px-3"
              >
                {() => (
                  <div class="flex flex-col gap-2 p-3">
                    <For each={props.secondary}>
                      {(action) => <ActionButton action={action} wide />}
                    </For>
                  </div>
                )}
              </Popover>
            </Show>
          }
        >
          <For each={props.secondary}>{(action) => <ActionButton action={action} />}</For>
        </Show>
        {props.extra}
      </div>
      <For each={all()}>{(action) => <Failure message={action.request.error()} />}</For>
    </div>
  );
}

/** A comment, posted with the user's `gh` login: the footer of the Comments panel. */
export function CommentForm(props: {
  repoId: string;
  kind: WorkKind;
  number: number;
  onDone: () => void;
}) {
  const app = useContext(AppContext);
  const id = createUniqueId();
  const hint = createUniqueId();
  const [text, setText] = createSignal("");
  const post = createRequest(async () => {
    await app.work.commentWork(props.repoId, props.kind, props.number, text());
    setText("");
    props.onDone();
  });
  return (
    <form class="flex flex-col gap-2" onSubmit={onFormSubmit(() => post.run())}>
      <label for={id} class="sr-only">
        Add a comment
      </label>
      <textarea
        id={id}
        rows={3}
        class="field min-h-24 w-full px-3 py-2"
        placeholder="Add a comment…"
        aria-describedby={hint}
        value={text()}
        onInput={(event) => setText(event.currentTarget.value)}
      />
      <div class="flex flex-wrap items-center justify-end gap-x-3 gap-y-1">
        <span id={hint} class="mr-auto text-xs text-muted">
          Markdown, posted on GitHub as you
        </span>
        <button type="submit" class="btn px-3" disabled={post.busy() || text().trim() === ""}>
          {post.busy() ? "Posting…" : "Comment"}
        </button>
      </div>
      <Failure message={post.error()} />
    </form>
  );
}

const mergeMethods: readonly { id: MergeMethod; label: string; hint: string }[] = [
  { id: "merge", label: "Create a merge commit", hint: "Every commit, and a merge commit" },
  { id: "squash", label: "Squash and merge", hint: "One commit on the base branch" },
  { id: "rebase", label: "Rebase and merge", hint: "Every commit, replayed on the base" },
];

/**
 * Merging: only here, behind a dialog that names the pull request, the method and the head
 * commit. The dialog asks for its confirmation when it opens and when the method changes,
 * bound to all three (GitHub work spec, section 7); the server checks each.
 */
function MergeButton(props: {
  detail: PullRequestDetail;
  repo: string;
  primary: boolean;
  onDone: () => void;
}) {
  const pull = () => props.detail.pull_request;
  return (
    <Popover
      label={`Merge pull request #${pull().number}`}
      trigger={<span>Merge…</span>}
      triggerClass={props.primary ? "btn btn-primary px-3" : "btn px-3"}
      wide
    >
      {(close) => (
        <MergeDialog detail={props.detail} repo={props.repo} close={close} onDone={props.onDone} />
      )}
    </Popover>
  );
}

/**
 * The merge dialog's confirmation: asked for the method chosen, kept only while that method is
 * still the one chosen. `undefined` until the server answers.
 */
function createMergeConfirmation(detail: () => PullRequestDetail) {
  const app = useContext(AppContext);
  const [token, setToken] = createSignal<string>();
  const [refused, setRefused] = createSignal<string>();
  let asked: MergeMethod | undefined;
  const ask = (method: MergeMethod): void => {
    asked = method;
    setToken(undefined);
    setRefused(undefined);
    const pull = detail().pull_request;
    const head_sha = detail().head_sha ?? undefined;
    if (head_sha === undefined) {
      setRefused("This server does not say which commit would be merged.");
      return;
    }
    const action = { action: "merge" as const, repo_id: pull.repo_id, number: pull.number };
    app.work.confirm({ ...action, method, head_sha }).then(
      // A later choice asked again; only its answer counts.
      (confirmation) => asked === method && setToken(confirmation.token),
      (error: unknown) => setRefused(errorMessage(error)),
    );
  };
  return { token, refused, ask };
}

function MergeDialog(props: {
  detail: PullRequestDetail;
  repo: string;
  close: () => void;
  onDone: () => void;
}) {
  const app = useContext(AppContext);
  const preselected = createMemo(() => preselectedMethod(props.detail.allowed_merge_methods));
  // Seeded once: a refreshed detail must never change the method the reader picked.
  const [method, setMethod] = createSignal<MergeMethod>(untrack(() => preselected().method));
  const { token, refused, ask } = createMergeConfirmation(() => props.detail);
  const pull = () => props.detail.pull_request;
  const head = () => props.detail.head_sha ?? undefined;
  onSettled(() => ask(method()));
  const choose = (chosen: MergeMethod) => {
    setMethod(chosen);
    ask(chosen);
  };
  const merge = createRequest(async () => {
    const confirmation = token();
    if (confirmation === undefined) return;
    await app.work.mergePullRequest(
      pull().repo_id,
      pull().number,
      { method: method(), confirm: pull().number, head_sha: head() },
      confirmation,
    );
    props.onDone();
  });
  const chosen = () => mergeMethods.find((one) => one.id === method())?.label ?? method();
  return (
    <div class="flex flex-col gap-4 p-3 text-sm" data-part="merge-dialog">
      <div class="flex flex-col gap-1">
        <p class="font-medium wrap-break-word">
          <span class="font-mono text-muted">#{pull().number}</span> {pull().title}
        </p>
        <p class="text-xs text-muted">
          Into <span class="font-mono text-fg">{pull().base ?? "its base"}</span> of {props.repo}.
          The branch is kept.
        </p>
        <Show when={head()}>
          {(sha) => (
            <p class="text-xs text-muted">
              Head <span class="font-mono text-fg">{sha().slice(0, 12)}</span>: if it moves before
              you confirm, nothing is merged.
            </p>
          )}
        </Show>
      </div>
      <fieldset class="flex flex-col gap-1.5">
        <legend class="mb-1 text-xs font-medium text-muted">Method</legend>
        <Show when={preselected().why}>
          {(why) => (
            <p class="text-xs text-muted" data-part="method-why">
              {why()} {mergeMethods.find((one) => one.id === preselected().method)?.label} is
              chosen.
            </p>
          )}
        </Show>
        <For each={mergeMethods}>
          {(one) => (
            <label class="choice flex min-h-11 items-center gap-3 px-3 py-1.5">
              <input
                type="radio"
                name="merge-method"
                value={one.id}
                checked={method() === one.id}
                onChange={() => choose(one.id)}
              />
              <span class="flex flex-col">
                <span>{one.label}</span>
                <span class="text-xs text-muted">{one.hint}</span>
              </span>
            </label>
          )}
        </For>
      </fieldset>
      <div class="flex flex-wrap items-center justify-end gap-2 border-t border-line pt-3">
        <button type="button" class="btn px-3" onClick={() => props.close()}>
          Cancel
        </button>
        <button
          type="button"
          class="btn btn-primary px-3"
          disabled={merge.busy() || token() === undefined}
          onClick={() => void merge.run().then(() => merge.error() === undefined && props.close())}
        >
          {merge.busy() ? "Merging…" : `${chosen()}: #${pull().number}`}
        </button>
      </div>
      <Failure message={refused()} />
      <Failure message={merge.error()} />
    </div>
  );
}

/** Ask for a review: the footer of the Reviews panel. */
export function ReviewerForm(props: { detail: PullRequestDetail; onDone: () => void }) {
  const app = useContext(AppContext);
  const id = createUniqueId();
  const [login, setLogin] = createSignal("");
  const ask = createRequest(async () => {
    const pull = props.detail.pull_request;
    await app.work.requestReview(pull.repo_id, pull.number, login());
    setLogin("");
    props.onDone();
  });
  return (
    <form class="flex flex-col gap-1.5" onSubmit={onFormSubmit(() => ask.run())}>
      <label for={id} class="text-xs font-medium text-muted">
        Ask for a review from
      </label>
      <div class="flex flex-wrap gap-2">
        <input
          id={id}
          class="field h-11 min-w-0 flex-1 basis-40 px-3 lg:h-9"
          placeholder="login or org/team"
          autocomplete="off"
          autocapitalize="off"
          spellcheck={false}
          value={login()}
          onInput={(event) => setLogin(event.currentTarget.value)}
        />
        <button type="submit" class="btn px-3" disabled={ask.busy() || login().trim() === ""}>
          Ask for a review
        </button>
      </div>
      <Failure message={ask.error()} />
    </form>
  );
}

/**
 * What can be done to a pull request: merge, or send its failing CI to an agent, as the
 * primary action; sessions on its branch and readiness beside it.
 */
export function PullRequestActions(props: {
  detail: PullRequestDetail;
  repo: string;
  onDone: () => void;
}) {
  const app = useContext(AppContext);
  const navigate = useNavigate();
  const pull = () => props.detail.pull_request;
  const start = (preset: PullRequestPreset) =>
    createRequest(async () => {
      const started = await app.work.startFromPullRequest(pull().repo_id, pull().number, {
        preset,
      });
      navigate(sessionPath(started.session.id));
    });
  const review: Action = {
    label: "Review in a session",
    busy: "Starting…",
    request: start("review"),
    title: "An agent reads it on its branch and reports; it changes nothing",
  };
  const fix: Action = {
    label: "Fix in a session",
    busy: "Starting…",
    request: start("fix"),
    title: "An agent works on its branch; shipping that session updates this pull request",
  };
  const sendCi: Action = {
    label: "Send failing CI to the agent",
    busy: "Sending…",
    request: createRequest(async () => {
      const sent = await app.work.sendFailingCi(pull().repo_id, pull().number, {});
      navigate(sessionPath(sent.session_id));
    }),
  };
  const ready: Action = {
    label: "Mark ready for review",
    busy: "Marking…",
    request: createRequest(async () => {
      await app.work.markReady(pull().repo_id, pull().number);
      props.onDone();
    }),
  };
  const failing = () => pull().checks === "failing";
  const onBranch = () => (pull().branch !== null ? [review, fix] : []);
  // Draft: ready is what moves it on. Open and failing: fix the checks first. Else: merge.
  const primary = (): Action | undefined => {
    if (pull().state === "draft") return ready;
    if (failing()) return sendCi;
    return undefined;
  };
  const secondary = (): Action[] => {
    const others = onBranch();
    return pull().state === "draft" && failing() ? [sendCi, ...others] : others;
  };
  return (
    <Show when={pull().state === "open" || pull().state === "draft"}>
      <ActionBar
        primary={primary()}
        secondary={secondary()}
        merge={
          <Show when={pull().state === "open"}>
            <MergeButton
              detail={props.detail}
              repo={props.repo}
              primary={primary() === undefined}
              onDone={props.onDone}
            />
          </Show>
        }
      />
    </Show>
  );
}

/** What can be done to an issue: a session from it as the primary action, close or reopen it. */
export function IssueActions(props: { detail: IssueDetail; repoId: string; onDone: () => void }) {
  const app = useContext(AppContext);
  const navigate = useNavigate();
  const issue = () => props.detail.issue;
  const start: Action = {
    label: "Start a session",
    busy: "Starting…",
    request: createRequest(async () => {
      const session = await app.createSession({
        prompt: "",
        issue: { repo_id: props.repoId, number: issue().number },
        repos: [],
      });
      navigate(sessionPath(session.id));
    }),
  };
  // Offered only when the settings name a project (GitHub work spec, section 5).
  const [project, setProject] = createSignal(false);
  const [added, setAdded] = createSignal(false);
  onSettled(() => {
    app.work.getProject().then(
      (view) => setProject(view.configured),
      () => setProject(false),
    );
  });
  const add: Action = {
    label: "Add to project",
    busy: "Adding…",
    request: createRequest(async () => {
      await app.work.addToProject({ repo_id: props.repoId, kind: "issue", number: issue().number });
      setAdded(true);
    }),
  };
  const toggleRequest = createRequest(async () => {
    const next = issue().state === "open" ? "closed" : "open";
    await app.work.setIssueState(props.repoId, issue().number, next);
    props.onDone();
  });
  const toggle = (): Action => ({
    label: issue().state === "open" ? "Close issue" : "Reopen issue",
    busy: "Saving…",
    request: toggleRequest,
  });
  const open = () => issue().state === "open";
  const secondary = () => [toggle(), ...(project() && !added() ? [add] : [])];
  return (
    <ActionBar
      primary={open() ? start : undefined}
      secondary={secondary()}
      extra={
        <Show when={added()}>
          <span class="text-sm text-muted">In the project</span>
        </Show>
      }
    />
  );
}
