// The right panel's Info tab: the task's steps, to-dos, pull requests, linked issues and
// artifacts, each a foldable outlined section (README "Decisions": every section folds).
import type { SetTodoRequest } from "@calin/client/gen/SetTodoRequest";
import type { TaskStep } from "@calin/client/gen/TaskStep";
import type { TaskTodo } from "@calin/client/gen/TaskTodo";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import { createEffect, createMemo, createSignal, For, onSettled, Show, useContext } from "solid-js";
import { createAction } from "../../app/action";
import { href } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { FormFactorContext } from "../../app/formFactor";
import { PairLink, usePaired } from "../../app/NotPaired";
import { taskTreeVersion, useSessionDetail, useSessionRepos } from "../../app/sessionDetail";
import { useAddress } from "../../app/useAddress";
import { useNow } from "../../app/useNow";
import { isOpen } from "../../model/task";
import { Check } from "../../ui/Check";
import { CiTag } from "../../ui/CiTag";
import { Failure } from "../../ui/Failure";
import { Row } from "../../ui/Row";
import { Section } from "../../ui/Section";
import { ArtifactDialog } from "../artifacts/ArtifactDialog";
import { KIND_LABEL, artifactKey, artifactName } from "../artifacts/model";
import { useTaskArtifacts } from "../artifacts/useTaskArtifacts";
import { AdvisorChoice, useAdvisor } from "../flow/Advisor";
import { AutoResumeChoice, useAutoResume } from "../flow/AutoResume";
import { useSessionView } from "../flow/useSessionView";
import { OpenOnGitHub, StateChip } from "../github/Chips";
import { ownerRepoOf, previewParam, repoKeyOf } from "../github/model";
import { ownerRepoOfRemote } from "../newtask/issueLink";
import { Editors } from "./OpenIn";
import {
  currentStep,
  issueOrigin,
  issuesOf,
  pullsByRepo,
  pullsCount,
  STEP_LOOK,
  stepTime,
  todosOf,
  worktreeOf,
} from "./info";

function Dot(props: { color: string; hollow?: boolean }) {
  return (
    <span
      class="inline-block size-2 flex-none rounded-full"
      style={
        props.hollow === true ? { border: `1px solid ${props.color}` } : { background: props.color }
      }
    />
  );
}

/**
 * The address that opens a pull request or an issue at full size over the task shown, without
 * leaving it; outside a task, its preview on the GitHub page.
 */
function useOpenOver(): (kind: "pull" | "issue", param: string) => string {
  const address = useAddress();
  return (kind, param) => {
    const here = address();
    if (here.view !== "task")
      return href({ view: "github", list: kind === "pull" ? "pulls" : "issues", preview: param });
    return href({ ...here, pull: undefined, issue: undefined, [kind]: param });
  };
}

/**
 * A pull request: its link to the preview, then the editor buttons for `path`, the worktree its
 * code is in (beside the link, not in it: a button inside a link is not valid).
 */
function PullItem(props: { pull: WorkPullRequest; path?: string }) {
  const openOver = useOpenOver();
  return (
    <span class="flex min-w-0 items-start gap-1 py-1" data-pull={props.pull.number}>
      <a
        href={openOver("pull", previewParam(repoKeyOf(props.pull), props.pull.number))}
        class="flex min-w-0 flex-1 flex-col gap-1"
      >
        <span class="flex min-w-0 gap-2">
          <span class="min-w-0 flex-1 break-words text-accent">{props.pull.title}</span>
          <span class="flex-none text-muted">#{props.pull.number}</span>
        </span>
        <span class="flex flex-wrap gap-2">
          <StateChip state={props.pull.state} />
          <CiTag state={props.pull.checks} />
        </span>
      </a>
      <OpenOnGitHub pull={props.pull} />
      <Show when={props.path !== undefined}>
        <Editors path={props.path} plain />
      </Show>
    </span>
  );
}

function TodoItem(props: {
  step: TaskStep;
  todo: TaskTodo;
  disabled: boolean;
  pending?: SetTodoRequest;
  save: (change: SetTodoRequest) => void;
}) {
  const blocks = () => {
    const todo = props.todo;
    return (
      todo.kind === "manual" && todo.blocking && !todo.done && props.step.state === "needs_user"
    );
  };
  const checked = () => {
    const change = props.pending;
    return change?.step === props.step.title && change.id === props.todo.id
      ? change.done
      : props.todo.done;
  };
  return (
    <Row class="flex-col items-start gap-1">
      <Check
        label={props.todo.text}
        checked={checked()}
        color={blocks() ? STEP_LOOK[props.step.state].color : undefined}
        disabled={props.todo.kind === "agent" || props.disabled || props.pending !== undefined}
        onChange={(done) => props.save({ step: props.step.title, id: props.todo.id, done })}
      />
      <Show when={blocks()}>
        <span class="max-w-full pl-7 text-small break-words desk:pl-6">
          Blocks {props.step.title}
        </span>
      </Show>
    </Row>
  );
}

function StepTodos(props: {
  steps: readonly TaskStep[];
  disabled: boolean;
  pending?: SetTodoRequest;
  save: (change: SetTodoRequest) => void;
}) {
  const paired = usePaired();
  return (
    <>
      <Show when={!paired()}>
        <Row>
          <PairLink />
        </Row>
      </Show>
      <For each={props.steps} keyed={(step) => step.title}>
        {(step) => (
          <div role="group" aria-label={step().title}>
            <h4 class="m-0 px-3 pt-2 text-small font-medium break-words">{step().title}</h4>
            <For each={step().todos} keyed={(todo) => todo.id}>
              {(todo) => (
                <TodoItem
                  step={step()}
                  todo={todo()}
                  disabled={!paired() || props.disabled}
                  pending={props.pending}
                  save={props.save}
                />
              )}
            </For>
          </div>
        )}
      </For>
    </>
  );
}

/** The right panel's Info tab (the default one). */
export function InfoPanel(props: { task: string }) {
  const { api, sessions, ui } = useContext(AppDataContext);
  const openOver = useOpenOver();
  const detail = useSessionDetail(() => props.task);
  const events = useSessionView(() => props.task);
  const artifacts = useTaskArtifacts(() => props.task);
  const [openKey, setOpenKey] = createSignal<string>();
  createEffect(
    () => props.task,
    () => setOpenKey(undefined),
  );
  const openArtifact = () => artifacts.byKey(openKey());

  // The pull requests of the task and of the sessions it dispatched, read again when one moves
  // and when the server read its repo's pull requests and found them changed.
  const [pulls, setPulls] = createSignal<readonly WorkPullRequest[]>([]);
  const [changes, setChanges] = createSignal(0);
  const treeVersion = createMemo(() => taskTreeVersion(sessions.list(), props.task));
  onSettled(() =>
    sessions.onWorkChanged((repoId) => {
      if (pulls().some((pull) => pull.repo_id === repoId)) setChanges((count) => count + 1);
    }),
  );
  createEffect(
    () => [props.task, treeVersion(), changes()] as const,
    ([id]) => {
      let current = true;
      api.sessionPullRequests(id).then(
        (list) => {
          if (current) setPulls(list);
        },
        () => undefined,
      );
      return () => {
        current = false;
      };
    },
  );

  // A step under way shows how long it has run; the clock moves twice a minute.
  const [now] = useNow(30_000);

  const steps = () => detail.detail()?.steps ?? [];
  const current = () => currentStep(steps());
  const checklists = createMemo(() => steps().filter((step) => step.todos?.length));
  const canEdit = () => {
    const session = sessions.get(props.task) ?? detail.detail()?.session;
    return (
      session !== undefined && !session.archived && isOpen(session.status) && !detail.problem()
    );
  };
  const save = createMemo(() => ({ task: props.task, ...createAction() }));
  const [pending, setPending] = createSignal<SetTodoRequest>();
  const setTodo = (change: SetTodoRequest) => {
    const action = save();
    action.run(async () => {
      setPending(change);
      try {
        await api.setTodo(action.task, change);
      } finally {
        if (action.task === props.task) await detail.refresh();
      }
    });
  };
  const todos = createMemo(() => todosOf(events.view().plan));
  const remaining = () => {
    const items = checklists().length ? checklists().flatMap((step) => step.todos ?? []) : todos();
    return items.length ? items.filter((todo) => !todo.done).length : undefined;
  };
  const { desk } = useContext(FormFactorContext);
  // Each registered repo's `owner/name` on GitHub: a pull request is matched to its repo by it,
  // since a clone's folder may be named otherwise than the repo.
  const [remotes, setRemotes] = createSignal<Readonly<Record<string, string>>>({});
  onSettled(() => {
    api.listRepos().then(
      (repos) =>
        setRemotes(
          Object.fromEntries(
            repos.flatMap((repo) => {
              const key = ownerRepoOfRemote(repo.remote_url) ?? ownerRepoOfRemote(repo.url);
              return key === undefined ? [] : [[repo.id, key]];
            }),
          ),
        ),
      () => undefined,
    );
  });
  const rows = createMemo(() =>
    pullsByRepo(detail.detail()?.repos ?? [], [...pulls()], (repoId) => remotes()[repoId]),
  );
  const others = useSessionRepos(() => {
    const ids = pulls().flatMap((pull) => pull.sessions.map((linked) => linked.session_id));
    const artifact = openArtifact();
    if (artifact && artifact.session_repo_id !== null) ids.push(artifact.session_id);
    return ids.filter((id) => id !== props.task);
  });
  const reposOf = (sessionId: string) =>
    sessionId === props.task ? detail.detail()?.repos : others(sessionId);
  const repoName = (repoId: string) =>
    detail.detail()?.repos.find((repo) => repo.repo_id === repoId)?.name ?? repoId;
  const issues = createMemo(() =>
    issuesOf(detail.detail()?.session.issue ?? null, detail.detail()?.links ?? [], repoName),
  );
  const setter = () => {
    const role = detail.detail()?.session.role;
    return role === undefined ? "set by the lead" : `set by ${role}`;
  };
  const fold = (name: string, folded = false) => ({
    open: !ui.isFolded(`info:${name}`, folded),
    onToggle: () => ui.toggleFold(`info:${name}`, folded),
  });
  // Hooks run here, in the body: a prop expression is read later, outside the owner.
  const autoResume = useAutoResume(() => props.task);
  const advisor = useAdvisor(() => props.task);

  return (
    <div class="py-1">
      <Show when={detail.problem()}>
        {(text) => (
          <p role="alert" class="m-0 px-4 py-2 text-small text-error">
            Could not read the task: {text()}
          </p>
        )}
      </Show>
      <Section title="Options" {...fold("options", true)}>
        <Row class="flex-col items-start">
          <AutoResumeChoice option={autoResume} />
          {/* The option is the task's: a child session has nothing to change. */}
          <Show
            when={
              detail.detail() !== undefined && detail.detail()?.session.parent_session_id == null
            }
          >
            <AdvisorChoice option={advisor} />
          </Show>
        </Row>
      </Section>
      <Section title="Steps" count={steps().length > 0 ? setter() : undefined} {...fold("steps")}>
        <For
          each={steps()}
          fallback={
            <Row>
              <span class="text-muted">No steps yet: the planner declares them as it works.</span>
            </Row>
          }
        >
          {(step, index) => (
            <Row selected={index() === current()}>
              <Dot color={STEP_LOOK[step.state].color} hollow={STEP_LOOK[step.state].hollow} />
              <span
                class={[
                  "min-w-0 flex-1 break-words",
                  { "font-medium": index() === current(), "text-muted": step.state === "pending" },
                ]}
              >
                {step.title}
                <Show when={step.detail}>
                  {(more) => <span class="text-muted"> {more()}</span>}
                </Show>
              </span>
              <span
                class="flex-none text-small"
                style={{
                  color: step.state === "done" ? "var(--c-muted)" : STEP_LOOK[step.state].color,
                }}
              >
                {stepTime(step, now())}
              </span>
            </Row>
          )}
        </For>
      </Section>
      <Section title="To do" count={remaining()} {...fold("todo")}>
        <Show
          when={checklists().length}
          fallback={
            <For
              each={todos()}
              fallback={
                <Row>
                  <span class="text-muted">No to-do list from the agents.</span>
                </Row>
              }
            >
              {(todo) => (
                <Row>
                  <Check label={todo.text} checked={todo.done} />
                  <Show when={todo.now}>
                    <span class="flex-none text-small text-working">now</span>
                  </Show>
                </Row>
              )}
            </For>
          }
        >
          <StepTodos
            steps={checklists()}
            pending={save().busy() ? pending() : undefined}
            save={setTodo}
            disabled={!canEdit()}
          />
        </Show>
        <Show when={save().problem()}>
          {(message) => (
            <Row>
              <Failure message={message()} />
            </Row>
          )}
        </Show>
      </Section>
      <Section title="Pull requests" count={pullsCount(rows())} {...fold("pulls")}>
        <For
          each={rows()}
          fallback={
            <Row>
              <span class="text-muted">No repo yet.</span>
            </Row>
          }
        >
          {(row) => (
            <Row>
              {/* The repo on a line of its own, whole; its pull requests under it. */}
              <span class="flex min-w-0 flex-1 flex-col">
                <span class="min-w-0 truncate font-code text-mono" title={row.repo}>
                  {row.repo}
                </span>
                {/* Each pull request opens its own worktree: a repo can have several, each from
                    its own session. A desk can open one, a phone cannot. */}
                <For
                  each={row.pulls}
                  fallback={
                    <span class="flex items-center gap-1">
                      <span class="min-w-0 flex-1 text-small text-muted">No pull request yet</span>
                      {/* Nothing opened yet: the repo's worktree in this task. */}
                      <Show when={desk() && row.path !== undefined}>
                        <Editors path={row.path} plain />
                      </Show>
                    </span>
                  }
                >
                  {(pull) => (
                    <PullItem pull={pull} path={desk() ? worktreeOf(pull, reposOf) : undefined} />
                  )}
                </For>
              </span>
            </Row>
          )}
        </For>
      </Section>
      <Section title="Issue" {...fold("issue")}>
        <For
          each={issues()}
          fallback={
            <Row>
              <span class="text-muted">No issue linked to this task.</span>
            </Row>
          }
        >
          {(issue) => (
            <Row
              href={openOver(
                "issue",
                previewParam(ownerRepoOf(issue.url) ?? issue.key.split("#")[0], issue.number),
              )}
            >
              <span class="max-w-24 min-w-12 flex-none font-code text-mono break-all">
                {issue.repo}
              </span>
              <span class="min-w-0 flex-1 break-words text-accent">{issue.title}</span>
              <span class="flex-none text-small text-muted">{issueOrigin(issue.origin)}</span>
              <span class="flex-none text-muted">#{issue.number}</span>
            </Row>
          )}
        </For>
      </Section>
      <Section title="Artifacts" count={(artifacts.list() ?? []).length} {...fold("artifacts")}>
        <For
          each={artifacts.list() ?? []}
          fallback={
            <Row>
              <span class="text-muted">
                {artifacts.problem() ??
                  "Nothing produced yet: pages, diagrams, images and documents show here."}
              </span>
            </Row>
          }
        >
          {(artifact) => (
            <Row onClick={() => setOpenKey(artifactKey(artifact))} class="items-start text-left">
              <span class="flex min-w-0 flex-1 flex-col">
                <span class="min-w-0 break-words text-accent">{artifactName(artifact)}</span>
                <span class="text-small text-muted">
                  {KIND_LABEL[artifact.kind]} · by {artifact.session_title}
                </span>
              </span>
            </Row>
          )}
        </For>
      </Section>
      <Show when={openArtifact()}>
        {(artifact) => (
          <ArtifactDialog
            task={props.task}
            artifact={artifact()}
            reposOf={reposOf}
            onClose={() => setOpenKey(undefined)}
          />
        )}
      </Show>
    </div>
  );
}
