// What waits for the user, in the conversation where it was asked (README "Colours"): a
// question with its answers, a permission with its three decisions, a stop with its ways to
// resume. Each acts through its own route; those routes need a paired browser.
import type { PermissionDecision } from "@calin/client/gen/PermissionDecision";
import type { PermissionRequest } from "@calin/client/gen/PermissionRequest";
import type { RunnerInfo } from "@calin/client/gen/RunnerInfo";
import { looseFences } from "@calin/client/markdown";
import type { QuestionOutcome, SessionView } from "@calin/client/sessionView";
import type { JSX } from "@solidjs/web";
import { createMemo, createSignal, For, Show, useContext } from "solid-js";
import { createAction } from "../../app/action";
import { createDraft } from "../../app/drafts";
import { AppDataContext } from "../../app/data";
import { PairLink } from "../../app/NotPaired";
import { Button } from "../../ui/Button";
import { Failure } from "../../ui/Failure";
import { StateIcon } from "../../ui/StateIcon";
import { STATE_LOOK, type TaskState } from "../../ui/states";
import { resumeTime, useAutoResume } from "./AutoResume";
import { Card, DECISION_WORDS } from "./Blocks";
import type { Block } from "./conversation";
import { Markdown } from "./Markdown";
import { runnerName } from "./team";

/** A card that waits for the user: its state's icon and colour, what is asked, by whom. */
function Asking(props: { state: TaskState; title: string; children: JSX.Element }) {
  const look = () => STATE_LOOK[props.state];
  return (
    <Card
      tone={look().color}
      who={
        <span class="flex items-center gap-2">
          <StateIcon state={props.state} />
          {props.title}
        </span>
      }
    >
      {props.children}
    </Card>
  );
}

/** Said once on a card when this browser cannot act: the routes need a paired browser. */
export function NotPaired(props: { paired: boolean }) {
  return (
    <Show when={!props.paired}>
      <p class="m-0 text-small text-muted">
        Answering, writing to an agent and resuming need a paired browser, and this one is not.{" "}
        <PairLink />.
      </p>
    </Show>
  );
}

/** The most lines the answer box grows to before it scrolls. */
const ANSWER_MAX_ROWS = 12;

const answered = (outcome: QuestionOutcome) =>
  outcome.state === "answered" ? outcome.answer : undefined;

/** A question from the agent: its suggested answers as buttons, and a box for any other. */
export function QuestionCard(props: {
  block: Extract<Block, { kind: "question" }>;
  sessionId: string;
  askedBy: string;
  paired: boolean;
}) {
  const { api } = useContext(AppDataContext);
  const action = createAction();
  const asked = () => `${props.sessionId}:${props.block.question.id}`;
  const typed = createDraft(() => `answer:${asked()}`);
  const noted = createDraft(() => `comment:${asked()}`);
  const draft = typed.text;
  const setDraft = typed.set;
  const comment = noted.text;
  const setComment = noted.set;
  const answer = (text: string) =>
    action.run(async () => {
      await api.answerQuestion(props.sessionId, props.block.question.id, {
        answer: text,
        ...(props.block.question.gate && comment().trim() !== ""
          ? { comment: comment().trim() }
          : {}),
      });
      typed.clear();
      noted.clear();
    });
  // A long answer shows whole while it is typed: the box grows with its lines, within limits.
  const rows = () => Math.min(ANSWER_MAX_ROWS, Math.max(2, draft().split("\n").length));
  const send = () => {
    if (draft().trim() !== "") answer(draft().trim());
  };
  return (
    <Show
      when={props.block.outcome.state === "pending"}
      fallback={
        <Show
          when={answered(props.block.outcome)}
          fallback={
            <span class="px-1 text-small text-muted">
              Question from {props.askedBy}, not answered in time: {props.block.question.text}
            </span>
          }
        >
          {(text) => (
            // The question stays as it was asked (it may be a whole plan), with the answer
            // under it, both drawn as the agents' texts are.
            <div data-part="question" class="contents">
              <Card who={`Question from ${props.askedBy}`} copy={text()}>
                <Markdown text={props.block.question.text} />
                <div
                  data-part="answer"
                  class="mt-2 flex flex-col gap-1 rounded-box border border-line bg-[color-mix(in_srgb,var(--c-accent)_12%,var(--c-card))] px-3 py-2"
                >
                  <span class="text-small font-medium text-accent">You answered</span>
                  <Markdown text={looseFences(text())} />
                </div>
              </Card>
            </div>
          )}
        </Show>
      }
    >
      <div data-part="question" class="contents">
        <Asking state="question" title={`Needs you · question from ${props.askedBy}`}>
          <Markdown text={props.block.question.text} />
          <div class="mt-2 flex flex-col gap-2 desk:flex-row desk:flex-wrap">
            <For each={props.block.question.options}>
              {(option) => (
                // The agent wrote the option: it can be a whole sentence.
                <Button
                  wrap
                  disabled={action.busy() || !props.paired}
                  onClick={() => answer(option)}
                >
                  {props.block.question.gate
                    ? option === "approve"
                      ? "Approve"
                      : "Reject"
                    : option}
                </Button>
              )}
            </For>
          </div>
          <Show
            when={props.block.question.gate}
            fallback={
              <form
                class="mt-2 flex items-end gap-2"
                onSubmit={(event) => {
                  event.preventDefault();
                  send();
                }}
              >
                {/* Several lines, as in the composer: Enter is a new line, Ctrl or Cmd with
                  Enter sends. */}
                <textarea
                  aria-label="Another answer"
                  placeholder="Another answer"
                  rows={rows()}
                  value={draft()}
                  onInput={(event) => setDraft(event.currentTarget.value)}
                  onKeyDown={(event) => {
                    if (event.key !== "Enter" || !(event.ctrlKey || event.metaKey)) return;
                    event.preventDefault();
                    send();
                  }}
                  class="min-h-11 min-w-0 flex-1 resize-none rounded-box border border-line bg-window px-3 py-2 text-body text-text placeholder:text-muted"
                />
                <Button
                  type="submit"
                  disabled={action.busy() || !props.paired || draft().trim() === ""}
                >
                  Answer
                </Button>
              </form>
            }
          >
            <input
              aria-label="A comment with the decision"
              placeholder="A comment with the decision (optional)"
              value={comment()}
              onInput={(event) => setComment(event.currentTarget.value)}
              class="mt-2 min-h-11 rounded-box border border-line bg-window px-3 text-body text-text placeholder:text-muted desk:min-h-8"
            />
          </Show>
          <NotPaired paired={props.paired} />
          <Failure message={action.problem()} />
        </Asking>
      </div>
    </Show>
  );
}

/**
 * Everything a permission request would run, as the decision covers it: a command in full (a
 * request's title is only its first line, cut), else the whole input.
 */
export function requestedInput(request: PermissionRequest): string {
  const input = request.input as unknown;
  if (typeof input === "object" && input !== null && !Array.isArray(input)) {
    const command = (input as Record<string, unknown>).command;
    if (typeof command === "string" && Object.keys(input).length === 1) return command;
  }
  const empty =
    input === null ||
    input === undefined ||
    (typeof input === "object" && Object.keys(input).length === 0);
  if (empty) return request.title;
  return JSON.stringify(input, null, 2);
}

const DECISIONS: readonly { decision: PermissionDecision; label: string }[] = [
  { decision: "allow", label: "Allow once" },
  { decision: "allow_session", label: "Allow for this agent" },
  { decision: "deny", label: "Deny" },
];

/** A permission the agent asks for: the call, then allow once, for the session, or deny. */
export function PermissionCard(props: {
  block: Extract<Block, { kind: "permission" }>;
  sessionId: string;
  askedBy: string;
  paired: boolean;
}) {
  const { api } = useContext(AppDataContext);
  const action = createAction();
  const decide = (decision: PermissionDecision) =>
    action.run(() => api.resolvePermission(props.sessionId, props.block.request.id, { decision }));
  const outcome = () => props.block.outcome;
  return (
    <Show
      when={outcome().state === "pending"}
      fallback={
        <span class="px-1 text-small text-muted">
          {props.block.request.tool_name}: {props.block.request.title} ·{" "}
          {(() => {
            const done = outcome();
            if (done.state === "resolved") return DECISION_WORDS[done.decision];
            return "nobody answered in time";
          })()}
        </span>
      }
    >
      <Asking state="permission" title={`Needs you · permission asked by ${props.askedBy}`}>
        <span>Use {props.block.request.tool_name}:</span>
        <pre
          tabindex="0"
          aria-label="What the agent asks to run"
          class="m-0 max-h-80 overflow-auto rounded-box border border-line bg-panel px-4 py-3 font-code text-mono whitespace-pre-wrap text-code-default"
        >
          {requestedInput(props.block.request)}
        </pre>
        <div class="mt-2 flex flex-col gap-2 desk:flex-row desk:flex-wrap">
          <For each={DECISIONS}>
            {(choice) => (
              <Button
                disabled={action.busy() || !props.paired}
                onClick={() => decide(choice.decision)}
              >
                {choice.label}
              </Button>
            )}
          </For>
        </div>
        <NotPaired paired={props.paired} />
        <Failure message={action.problem()} />
      </Asking>
    </Show>
  );
}

/** Why a session stopped, as the resume card says it. */
export type Stop = { kind: "limit" | "error" | "stopped"; message: string | undefined };

/** Whether a session stopped and why: failed, stopped by the user, or held for a usage limit. */
export function stopOf(view: SessionView): Stop | undefined {
  const lastError = view.transcript.findLast((entry) => entry.kind === "error");
  const said = lastError?.kind === "error" ? lastError.message : undefined;
  if (view.status === "failed") return { kind: "error", message: view.statusReason ?? said };
  if (view.status === "cancelled") return { kind: "stopped", message: undefined };
  if (view.status === "waiting" && view.statusReason === "limit")
    return { kind: "limit", message: said };
  return undefined;
}

const STOP_TITLE: Record<Stop["kind"], string> = {
  limit: "Usage limit reached",
  error: "Stopped with an error",
  stopped: "Stopped",
};

export type ResumeTarget = {
  sessionId: string;
  runner: string;
  paired: boolean;
  archived: boolean;
};

export function useResume(props: ResumeTarget) {
  const { api, sessions } = useContext(AppDataContext);
  const action = createAction();
  const archived = () => props.archived || sessions.get(props.sessionId)?.archived === true;
  const disabled = () => action.busy() || !props.paired || archived();
  let pending = false;
  const resume = (kind: Stop["kind"]) => {
    if (pending || disabled()) return;
    action.run(async () => {
      pending = true;
      try {
        if (kind === "limit") await api.resumeSession(props.sessionId);
        else await api.resumeSession(props.sessionId, { runner: props.runner });
      } finally {
        pending = false;
      }
    });
  };
  return { action, resume, disabled, archived };
}

/**
 * A session that stopped: what happened, that its worktrees keep the work, and how to go on:
 * on the same runner, or on another runner and model chosen with buttons.
 */
export function ResumeCard(
  props: ResumeTarget & {
    stop: Stop;
    agentName: string;
    model: string | undefined;
    /** When Calin continues this session by itself (Unix ms), when it is armed to. */
    resumeAt?: number | null;
  },
) {
  const { api } = useContext(AppDataContext);
  const { action, resume, disabled } = useResume(props);
  const auto = useAutoResume(() => props.sessionId);
  const [runners, setRunners] = createSignal<readonly RunnerInfo[]>([]);
  void api.listRunners().then(setRunners, () => undefined);
  const [runner, setRunner] = createSignal<string | undefined>();
  const [model, setModel] = createSignal<string | undefined>();
  const picked = createMemo(() => runners().find((one) => one.id === runner()));
  const sameRunner = () => (props.stop.kind === "limit" ? "Resume now" : "Resume");
  return (
    <Asking state="error" title={`${STOP_TITLE[props.stop.kind]} · ${props.agentName}`}>
      <Show when={props.stop.message}>
        {(text) => (
          <pre class="m-0 overflow-x-auto rounded-box border border-line bg-panel px-4 py-3 font-code text-mono whitespace-pre-wrap text-code-default">
            {text()}
          </pre>
        )}
      </Show>
      <span>
        Nothing is lost: the worktrees keep the work.{" "}
        {props.stop.kind === "limit"
          ? "Resume now, or go on with another runner."
          : "Resume where it stopped, or go on with another runner."}
      </span>
      <Show when={props.stop.kind === "limit"}>
        <div class="flex flex-wrap items-center gap-2">
          <span>
            {!auto.on()
              ? "Automatic resume is off for this task."
              : typeof props.resumeAt === "number"
                ? `Continues automatically at ${resumeTime(props.resumeAt, Date.now())}.`
                : "Calin cannot tell when usage is back, so it waits for you."}
          </span>
          <Button
            size="small"
            disabled={auto.busy() || !props.paired}
            onClick={() => auto.set(!auto.on())}
          >
            {auto.on() ? "Turn off for this task" : "Continue when usage is back"}
          </Button>
        </div>
        <Failure message={auto.problem()} />
      </Show>
      <div class="mt-2 flex flex-col gap-2 desk:flex-row desk:flex-wrap">
        <Button disabled={disabled()} onClick={() => resume(props.stop.kind)}>
          {sameRunner()} on {runnerName(props.runner)}
          {props.model === undefined ? "" : ` · ${props.model}`}
        </Button>
      </div>
      <Show when={runners().length > 0}>
        <span class="mt-2 text-small text-muted">Or another runner</span>
        <div role="group" aria-label="Runner" class="flex flex-wrap gap-2">
          <For each={runners()}>
            {(one) => (
              <Button
                size="small"
                selected={runner() === one.id}
                onClick={() => {
                  setRunner(one.id);
                  setModel(undefined);
                }}
              >
                {runnerName(one.id)}
              </Button>
            )}
          </For>
        </div>
        <Show when={picked()}>
          {(one) => (
            <div role="group" aria-label="Model" class="flex flex-wrap gap-2">
              <Button
                size="small"
                selected={model() === undefined}
                onClick={() => setModel(undefined)}
              >
                Default
              </Button>
              <For each={one().models}>
                {(choice) => (
                  <Button
                    size="small"
                    selected={model() === choice.id}
                    onClick={() => setModel(choice.id)}
                  >
                    {choice.label}
                  </Button>
                )}
              </For>
            </div>
          )}
        </Show>
        <Show when={picked()}>
          {(one) => (
            <div>
              <Button
                variant="primary"
                disabled={disabled()}
                onClick={() =>
                  action.run(() =>
                    api.resumeSession(props.sessionId, {
                      runner: one().id,
                      ...(model() === undefined ? {} : { model: model() }),
                    }),
                  )
                }
              >
                Resume on {runnerName(one().id)}
                {model() === undefined
                  ? ""
                  : ` · ${one().models.find((choice) => choice.id === model())?.label ?? model()}`}
              </Button>
            </div>
          )}
        </Show>
      </Show>
      <NotPaired paired={props.paired} />
      <Failure message={action.problem()} />
    </Asking>
  );
}
