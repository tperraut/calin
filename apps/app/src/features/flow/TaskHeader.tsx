// The task header's own parts: the title, renamed in place, the effort of the agent the user
// looks at (the planner unless `?agent=` names another), changed from a list, and Stop task.
import type { Effort } from "@calin/client/gen/Effort";
import type { TeamMember } from "@calin/client/gen/TeamMember";
import { createEffect, createMemo, createSignal, For, Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { sessionVersion } from "../../app/sessionDetail";
import { EFFORTS } from "../../model/choices";
import { canStop } from "../../model/task";
import { Button } from "../../ui/Button";
import { ConfirmDialog } from "../../ui/Dialog";
import { Icon } from "../../ui/Icon";
import { IconButton } from "../../ui/IconButton";
import { Popover } from "../../ui/Popover";

/** Longer than this, the server refuses a title (`RenameSessionRequest`). */
export const TITLE_MAX = 200;

/** A title the server takes: one line, not blank, at most 200 characters; else why not. */
export function titleProblem(title: string): string | undefined {
  const text = title.trim();
  if (text === "") return "A title cannot be blank.";
  if (text.includes("\n")) return "A title is one line.";
  if (Array.from(text).length > TITLE_MAX) return `A title has at most ${TITLE_MAX} characters.`;
  return undefined;
}

/** The task's title; a click turns it into a field that renames the task (Enter saves, Escape cancels). */
export function TaskTitle(props: { task: string; title: string | undefined; fallback: string }) {
  const { api } = useContext(AppDataContext);
  const [editing, setEditing] = createSignal(false);
  const [draft, setDraft] = createSignal("");
  const [saving, setSaving] = createSignal(false);
  const [problem, setProblem] = createSignal<string | undefined>();
  let cancelled = false;
  const start = () => {
    cancelled = false;
    setDraft(props.title ?? "");
    setProblem(undefined);
    setEditing(true);
  };
  const save = () => {
    const wrong = titleProblem(draft());
    if (wrong !== undefined) {
      setProblem(wrong);
      return;
    }
    if (draft().trim() === props.title) {
      setEditing(false);
      return;
    }
    setSaving(true);
    api.renameSession(props.task, draft().trim()).then(
      () => {
        setSaving(false);
        setEditing(false);
      },
      (error: unknown) => {
        setSaving(false);
        setProblem(`Not renamed: ${messageOf(error)}`);
      },
    );
  };
  return (
    <Show
      when={editing()}
      fallback={
        <h1 class="m-0 min-w-0 text-title font-semibold">
          <Show when={props.title} fallback={props.fallback}>
            {(title) => (
              <button
                type="button"
                title="Rename the task"
                aria-label={`${title()}. Rename the task`}
                onClick={start}
                class="rounded-small px-1 text-left hover:bg-selected"
              >
                {title()}
              </button>
            )}
          </Show>
        </h1>
      }
    >
      <form
        class="flex min-w-0 flex-1 flex-col gap-1"
        onSubmit={(event) => {
          event.preventDefault();
          save();
        }}
      >
        <input
          ref={(element) => queueMicrotask(() => element.select())}
          aria-label="Title of the task"
          value={draft()}
          maxlength={TITLE_MAX}
          disabled={saving()}
          onInput={(event) => setDraft(event.currentTarget.value)}
          onKeyDown={(event) => {
            if (event.key !== "Escape") return;
            // Removing the field may blur it: the blur must not save what Escape left.
            cancelled = true;
            setEditing(false);
          }}
          onBlur={() => {
            if (!saving() && !cancelled) save();
          }}
          class="min-h-11 min-w-0 rounded-box border border-accent bg-window px-2 text-title font-semibold text-text desk:min-h-8"
        />
        <Show when={problem()}>
          {(text) => (
            <span role="alert" class="text-small text-error">
              {text()}
            </span>
          )}
        </Show>
      </form>
    </Show>
  );
}

/**
 * Stops the task after a confirmation: its agents end, and it and every session it started are
 * cancelled (`POST /sessions/{id}/stop`). Shown only while the server takes a stop.
 */
export function TaskStop(props: { task: string }) {
  const { sessions } = useContext(AppDataContext);
  // The task the dialog asks about: the one it was opened on, whatever the page shows after.
  const [asking, setAsking] = createSignal<string | undefined>();
  const [busy, setBusy] = createSignal(false);
  const [problem, setProblem] = createSignal<string | undefined>();
  // Another task in the same header: the question was not about it.
  createEffect(
    () => props.task,
    () => setAsking(undefined),
  );
  const stoppable = () => {
    const status = sessions.get(props.task)?.status;
    return status !== undefined && canStop(status);
  };
  const stop = () => {
    const task = asking();
    if (task === undefined) return;
    setBusy(true);
    setProblem(undefined);
    sessions.stop(task).then(
      () => {
        setBusy(false);
        setAsking(undefined);
      },
      (error: unknown) => {
        setBusy(false);
        setProblem(`Not stopped: ${messageOf(error)}`);
      },
    );
  };
  return (
    <>
      <Show when={stoppable()}>
        <IconButton
          icon="stopTask"
          label="Stop task"
          tooltip="Stop task: end its agents and cancel it"
          variant="boxed"
          onClick={() => {
            setProblem(undefined);
            setAsking(props.task);
          }}
        />
      </Show>
      <ConfirmDialog
        open={asking() !== undefined}
        title={`Stop “${sessions.get(asking() ?? "")?.title ?? "this task"}”?`}
        confirm="Stop the task"
        busy={busy()}
        problem={problem()}
        onConfirm={stop}
        onClose={() => setAsking(undefined)}
      >
        <p class="m-0 text-muted">
          Its agents end now, and the task is cancelled with every task it started. The worktrees
          and their changes stay. A message to the task starts its agent again.
        </p>
      </ConfirmDialog>
    </>
  );
}

/** The agent of a team whose effort the header shows: the one opened, else the planner. */
export function memberOf(
  team: readonly TeamMember[],
  agent: string | undefined,
): TeamMember | undefined {
  return team.find((member) => member.agent_id === agent) ?? team[0];
}

/**
 * The effort of the agent the user looks at, as a list that changes it from the agent's next
 * message (`PUT /sessions/{id}/effort`). A subagent has none of its own: its lead's shows.
 */
export function TaskEffort(props: { task: string; agent: string | undefined }) {
  const { api, sessions } = useContext(AppDataContext);
  const [team, setTeam] = createSignal<readonly TeamMember[]>([]);
  const treeVersion = createMemo(() =>
    sessions
      .list()
      .filter((session) => session.root_session_id === props.task)
      .map(sessionVersion)
      .join("|"),
  );
  createEffect(
    () => [props.task, treeVersion()] as const,
    ([id]) => {
      let current = true;
      api.getTeam(id).then(
        (members) => {
          if (current) setTeam(members);
        },
        () => undefined,
      );
      return () => {
        current = false;
      };
    },
  );
  const member = createMemo(() => memberOf(team(), props.agent));
  const [open, setOpen] = createSignal(false);
  // What the user picked, for the session it was picked for: shown until the team says so too.
  const [changed, setChanged] = createSignal<{ session: string; effort: Effort | null }>();
  const picked = () => (changed()?.session === member()?.session_id ? changed() : undefined);
  const [problem, setProblem] = createSignal<string | undefined>();
  const effort = (): Effort | null => {
    const mine = picked();
    return mine === undefined ? (member()?.effort ?? null) : mine.effort;
  };
  let anchor: HTMLSpanElement | undefined;
  const pick = (next: Effort | null) => {
    const target = member();
    setOpen(false);
    if (target === undefined) return;
    setProblem(undefined);
    api.setEffort(target.session_id, next).then(
      () => setChanged({ session: target.session_id, effort: next }),
      (error: unknown) => setProblem(`Effort not changed: ${messageOf(error)}`),
    );
  };
  return (
    <Show when={member()}>
      {(shown) => (
        <span class="flex flex-wrap items-center gap-2">
          <span ref={(element) => (anchor = element)} class="inline-flex">
            <Button size="small" onClick={() => setOpen((was) => !was)}>
              effort: {effort() ?? "default"}
              <Icon name="unfolded" size={16} />
            </Button>
          </span>
          <Popover
            open={open()}
            anchor={anchor}
            label={`Effort of ${shown().role ?? shown().name}`}
            onClose={() => setOpen(false)}
          >
            <span class="text-small text-muted">
              Effort of {shown().role ?? shown().name}, from its next message
            </span>
            <div role="group" aria-label="Effort" class="flex flex-col gap-1">
              <For each={EFFORTS}>
                {(level) => (
                  <Button
                    size="small"
                    selected={effort() === level.value}
                    onClick={() => pick(level.value)}
                  >
                    {level.label}
                  </Button>
                )}
              </For>
              <Button size="small" selected={effort() === null} onClick={() => pick(null)}>
                the runner's default
              </Button>
            </div>
          </Popover>
          <Show when={picked() !== undefined}>
            <span class="text-small text-question">applies from the next message</span>
          </Show>
          <Show when={problem()}>
            {(text) => (
              <span role="alert" class="text-small text-error">
                {text()}
              </span>
            )}
          </Show>
        </span>
      )}
    </Show>
  );
}
