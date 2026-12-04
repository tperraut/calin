import type { Session } from "@calin/client/gen/Session";
import { createSignal, For, Show, useContext } from "solid-js";
import { href } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { GROUP_LABEL, listTasks, type TaskGroup } from "../../model/task";
import { Button } from "../../ui/Button";
import { Row } from "../../ui/Row";
import { Section } from "../../ui/Section";
import { STATE_LOOK } from "../../ui/states";
import { SubSection } from "../../ui/SubSection";
import { TaskRow } from "./TaskRow";

/** How many archived tasks the list shows before "All archived tasks". */
export const ARCHIVED_SHOWN = 4;

const messageOf = (error: unknown): string =>
  error instanceof Error ? error.message : String(error);

/**
 * The Current tasks section: pinned, needs you, in progress and done, then the last archived
 * ones. Live from the server; each group folds, and this browser remembers it.
 */
export function CurrentTasks() {
  const { sessions, ui } = useContext(AppDataContext);
  const list = () => listTasks(sessions.list());
  const [problem, setProblem] = createSignal<string | undefined>();

  const setArchived = (session: Session, archived: boolean) => {
    setProblem(undefined);
    sessions.setArchived(session.id, archived).catch((error: unknown) => {
      const doing = archived ? "archive" : "unarchive";
      setProblem(`Could not ${doing} “${session.title}”: ${messageOf(error)}`);
    });
  };
  const groupKey = (group: TaskGroup | "archived") => `tasks:${group}`;

  return (
    <Section
      title="Current tasks"
      count={list().current}
      open={!ui.isFolded("tasks")}
      onToggle={() => ui.toggleFold("tasks")}
    >
      <Show when={problem() ?? (sessions.loaded() ? undefined : sessions.problem())}>
        {(text) => (
          <p
            role="alert"
            class="m-0 border-t border-divider px-3 py-2 text-small text-error desk:border-t-0"
          >
            {text()}
          </p>
        )}
      </Show>
      <Show when={sessions.loaded() && list().current === 0}>
        <Row>
          <span class="text-muted">
            No task yet. <a href={href({ view: "new" })}>Start one</a>
          </span>
        </Row>
      </Show>
      <For each={list().groups}>
        {(entry) => (
          <SubSection
            title={GROUP_LABEL[entry.group]}
            count={entry.tasks.length}
            dot={
              entry.group === "needs-you"
                ? { color: STATE_LOOK.question.color, label: "Something waits for you" }
                : undefined
            }
            open={!ui.isFolded(groupKey(entry.group))}
            onToggle={() => ui.toggleFold(groupKey(entry.group))}
          >
            <For each={entry.tasks}>
              {(session) => (
                <TaskRow session={session} onArchive={(task) => setArchived(task, true)} />
              )}
            </For>
          </SubSection>
        )}
      </For>
      <Show when={list().archived.length > 0}>
        <SubSection
          title="Archived"
          count={list().archived.length}
          open={!ui.isFolded(groupKey("archived"), true)}
          onToggle={() => ui.toggleFold(groupKey("archived"), true)}
        >
          <For each={list().archived.slice(0, ARCHIVED_SHOWN)}>
            {(session) => (
              <div class="flex items-center gap-2 border-t border-divider bg-panel py-2 pr-2 pl-3 desk:border-t-0 desk:bg-transparent desk:py-1">
                <span class="min-w-0 flex-1 text-muted">{session.title}</span>
                <Button size="small" onClick={() => setArchived(session, false)}>
                  Unarchive
                </Button>
              </div>
            )}
          </For>
          <Row href={href({ view: "archived" })} class="text-accent">
            All archived tasks
          </Row>
        </SubSection>
      </Show>
    </Section>
  );
}
