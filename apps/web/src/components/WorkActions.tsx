import { useNavigate } from "@solidjs/router";
import { createSignal, createUniqueId, For, onSettled, Show, useContext } from "solid-js";
import type { IssueDetail } from "../gen/IssueDetail";
import type { MergeMethod } from "../gen/MergeMethod";
import type { PullRequestDetail } from "../gen/PullRequestDetail";
import type { PullRequestPreset } from "../gen/PullRequestPreset";
import type { WorkKind } from "../gen/WorkKind";
import { errorMessage } from "../lib/errors";
import { createRequest, type Request } from "../lib/request";
import { sessionPath } from "../panels/registry";
import { AppContext } from "../state/app";
import { Popover } from "./Popover";

// What the user can do to an issue or a pull request (GitHub work spec,
// section 3). Each button is one call; the page reads the item again after.

/** The server's reason under the control that failed. */
function Failure(props: { request: Request<never[]> | Request<[string]> }) {
  return (
    <Show when={props.request.error()}>
      {(message) => (
        <p role="alert" class="text-xs wrap-break-word text-tone-danger">
          {message()}
        </p>
      )}
    </Show>
  );
}

function ActionButton(props: { request: Request; label: string; busy: string; danger?: boolean }) {
  return (
    <button
      type="button"
      class={["btn px-3 text-sm", { "text-tone-danger": props.danger === true }]}
      disabled={props.request.busy()}
      onClick={() => void props.request.run()}
    >
      {props.request.busy() ? props.busy : props.label}
    </button>
  );
}

/** A comment, posted with the user's `gh` login. */
export function CommentForm(props: {
  repoId: string;
  kind: WorkKind;
  number: number;
  onDone: () => void;
}) {
  const app = useContext(AppContext);
  const id = createUniqueId();
  const [text, setText] = createSignal("");
  const post = createRequest(async () => {
    await app.work.commentWork(props.repoId, props.kind, props.number, text());
    setText("");
    props.onDone();
  });
  return (
    <form
      class="flex flex-col gap-2"
      onSubmit={(event) => {
        event.preventDefault();
        void post.run();
      }}
    >
      <label for={id} class="text-sm font-semibold">
        Add a comment
      </label>
      <textarea
        id={id}
        rows={3}
        class="field min-h-24 w-full px-3 py-2"
        placeholder="Markdown; posted on GitHub as you"
        value={text()}
        onInput={(event) => setText(event.currentTarget.value)}
      />
      <div class="flex items-center gap-2">
        <button
          type="submit"
          class="btn px-3 text-sm"
          disabled={post.busy() || text().trim() === ""}
        >
          {post.busy() ? "Posting…" : "Comment"}
        </button>
        <Failure request={post} />
      </div>
    </form>
  );
}

const mergeMethods: readonly { id: MergeMethod; label: string; hint: string }[] = [
  { id: "squash", label: "Squash and merge", hint: "One commit on the base branch" },
  { id: "merge", label: "Create a merge commit", hint: "Every commit, and a merge commit" },
  { id: "rebase", label: "Rebase and merge", hint: "Every commit, replayed on the base" },
];

/**
 * Merging: only here, behind a dialog that names the pull request, the method and the head
 * commit. The dialog asks for its confirmation when it opens and when the method changes,
 * bound to all three (GitHub work spec, section 7); the server checks each.
 */
function MergeButton(props: { detail: PullRequestDetail; repo: string; onDone: () => void }) {
  const pull = () => props.detail.pull_request;
  return (
    <Popover
      label={`Merge pull request #${pull().number}`}
      trigger={<span>Merge…</span>}
      triggerClass="btn px-3 text-sm"
    >
      {(close) => (
        <MergeDialog detail={props.detail} repo={props.repo} close={close} onDone={props.onDone} />
      )}
    </Popover>
  );
}

function MergeDialog(props: {
  detail: PullRequestDetail;
  repo: string;
  close: () => void;
  onDone: () => void;
}) {
  const app = useContext(AppContext);
  const [method, setMethod] = createSignal<MergeMethod>("squash");
  const [token, setToken] = createSignal<string>();
  const [refused, setRefused] = createSignal<string>();
  const pull = () => props.detail.pull_request;
  const head = () => props.detail.head_sha ?? undefined;
  const ask = (chosen: MergeMethod) => {
    setToken(undefined);
    setRefused(undefined);
    const head_sha = head();
    if (head_sha === undefined) {
      setRefused("This server does not say which commit would be merged.");
      return;
    }
    const action = { action: "merge" as const, repo_id: pull().repo_id, number: pull().number };
    app.work.confirm({ ...action, method: chosen, head_sha }).then(
      (confirmation) => {
        // A later choice asked again; only its answer counts.
        if (method() === chosen) setToken(confirmation.token);
      },
      (error: unknown) => setRefused(errorMessage(error)),
    );
  };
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
    <div class="flex flex-col gap-3 p-3 text-sm" data-part="merge-dialog">
      <p class="wrap-break-word">
        Merge <span class="font-mono">#{pull().number}</span>{" "}
        <span class="font-medium">{pull().title}</span> of {props.repo} into{" "}
        <span class="font-mono">{pull().base ?? "its base"}</span>? The branch is kept.
      </p>
      <Show when={head()}>
        {(sha) => (
          <p class="text-xs text-muted">
            Head commit <span class="font-mono">{sha().slice(0, 12)}</span>: if it changes before
            you confirm, nothing is merged.
          </p>
        )}
      </Show>
      <fieldset class="flex flex-col gap-1">
        <legend class="mb-1 text-xs text-muted">How</legend>
        <For each={mergeMethods}>
          {(one) => (
            <label class="choice flex min-h-11 items-center gap-2 px-3">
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
      <div class="flex flex-wrap items-center gap-2">
        <button
          type="button"
          class="btn btn-primary px-3"
          disabled={merge.busy() || token() === undefined}
          onClick={() => void merge.run().then(() => merge.error() === undefined && props.close())}
        >
          {merge.busy() ? "Merging…" : `${chosen()}: #${pull().number}`}
        </button>
        <button type="button" class="btn px-3" onClick={() => props.close()}>
          Cancel
        </button>
      </div>
      <Show when={refused()}>
        {(message) => (
          <p role="alert" class="text-xs wrap-break-word text-tone-danger">
            {message()}
          </p>
        )}
      </Show>
      <Failure request={merge} />
    </div>
  );
}

function ReviewerForm(props: { detail: PullRequestDetail; onDone: () => void }) {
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
    <form
      class="flex flex-wrap items-center gap-2"
      onSubmit={(event) => {
        event.preventDefault();
        void ask.run();
      }}
    >
      <label for={id} class="sr-only">
        Ask for a review from
      </label>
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
      <button type="submit" class="btn px-3 text-sm" disabled={ask.busy() || login().trim() === ""}>
        Ask for a review
      </button>
      <Failure request={ask} />
    </form>
  );
}

/** What can be done to a pull request: sessions on its branch, CI, readiness, review, merge. */
export function PullRequestActions(props: {
  detail: PullRequestDetail;
  repo: string;
  onDone: () => void;
}) {
  const app = useContext(AppContext);
  const navigate = useNavigate();
  const pull = () => props.detail.pull_request;
  const open = () => pull().state === "open" || pull().state === "draft";
  const start = (preset: PullRequestPreset) =>
    createRequest(async () => {
      const started = await app.work.startFromPullRequest(pull().repo_id, pull().number, {
        preset,
      });
      navigate(sessionPath(started.session.id));
    });
  const review = start("review");
  const fix = start("fix");
  const sendCi = createRequest(async () => {
    const sent = await app.work.sendFailingCi(pull().repo_id, pull().number, {});
    navigate(sessionPath(sent.session_id));
  });
  const ready = createRequest(async () => {
    await app.work.markReady(pull().repo_id, pull().number);
    props.onDone();
  });
  return (
    <Show when={open()}>
      <section class="flex flex-col gap-2" aria-label="Actions" data-part="actions">
        <div class="flex flex-wrap items-center gap-2">
          <Show when={pull().branch !== null}>
            <ActionButton request={review} label="Review in a session" busy="Starting…" />
            <ActionButton request={fix} label="Fix in a session" busy="Starting…" />
          </Show>
          <Show when={pull().checks === "failing"}>
            <ActionButton request={sendCi} label="Send failing CI to the agent" busy="Sending…" />
          </Show>
          <Show when={pull().state === "draft"}>
            <ActionButton request={ready} label="Mark ready for review" busy="Marking…" />
          </Show>
          <Show when={pull().state === "open"}>
            <MergeButton detail={props.detail} repo={props.repo} onDone={props.onDone} />
          </Show>
        </div>
        <For each={[review, fix, sendCi, ready]}>{(request) => <Failure request={request} />}</For>
        <ReviewerForm detail={props.detail} onDone={props.onDone} />
      </section>
    </Show>
  );
}

/** What can be done to an issue: a session from it, close or reopen it. */
export function IssueActions(props: { detail: IssueDetail; repoId: string; onDone: () => void }) {
  const app = useContext(AppContext);
  const navigate = useNavigate();
  const issue = () => props.detail.issue;
  const start = createRequest(async () => {
    const session = await app.createSession({
      prompt: "",
      issue: { repo_id: props.repoId, number: issue().number },
      repos: [],
    });
    navigate(sessionPath(session.id));
  });
  // Offered only when the settings name a project (GitHub work spec, section 5).
  const [project, setProject] = createSignal(false);
  const [added, setAdded] = createSignal(false);
  onSettled(() => {
    app.work.getProject().then(
      (view) => setProject(view.configured),
      () => setProject(false),
    );
  });
  const add = createRequest(async () => {
    await app.work.addToProject({ repo_id: props.repoId, kind: "issue", number: issue().number });
    setAdded(true);
  });
  const toggle = createRequest(async () => {
    const next = issue().state === "open" ? "closed" : "open";
    await app.work.setIssueState(props.repoId, issue().number, next);
    props.onDone();
  });
  return (
    <section class="flex flex-col gap-2" aria-label="Actions" data-part="actions">
      <div class="flex flex-wrap items-center gap-2">
        <Show when={issue().state === "open"}>
          <ActionButton request={start} label="Start a session" busy="Starting…" />
        </Show>
        <ActionButton
          request={toggle}
          label={issue().state === "open" ? "Close issue" : "Reopen issue"}
          busy="Saving…"
        />
        <Show when={project()}>
          <Show when={!added()} fallback={<span class="text-sm text-muted">In the project</span>}>
            <ActionButton request={add} label="Add to project" busy="Adding…" />
          </Show>
        </Show>
      </div>
      <Failure request={start} />
      <Failure request={toggle} />
      <Failure request={add} />
    </section>
  );
}
