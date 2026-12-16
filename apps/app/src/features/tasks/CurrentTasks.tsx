import type { Session } from "@calin/client/gen/Session";
import { For, Show, useContext } from "solid-js";
import { href, showsTask, taskHref } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { useAddress } from "../../app/useAddress";
import { GROUP_LABEL, listTasks, type TaskGroup } from "../../model/task";
import { Button } from "../../ui/Button";
import { Row, SELECTED } from "../../ui/Row";
import { Section } from "../../ui/Section";
import { STATE_LOOK } from "../../ui/states";
import { SubSection } from "../../ui/SubSection";
import { useTaskActions } from "./actions";
import { ArchiveDialog } from "./ArchiveDialog";
import { TaskRow } from "./TaskRow";

/** How many archived tasks the list shows before "All archived tasks". */
export const ARCHIVED_SHOWN = 4;

/**
 * The Current tasks section: pinned, needs you, in progress and done, then the last archived
 * ones. Live from the server; each group folds, and this browser remembers it.
 */
export function CurrentTasks() {
  const { sessions, ui } = useContext(AppDataContext);
  const list = () => listTasks(sessions.list());
  const actions = useTaskActions();
  const groupKey = (group: TaskGroup | "archived") => `tasks:${group}`;
  const address = useAddress();
  const open = (session: Session) => showsTask(address(), session.id);

  return (
    <Section
      title="Current tasks"
      count={list().current}
      open={!ui.isFolded("tasks")}
      onToggle={() => ui.toggleFold("tasks")}
    >
      <Show when={actions.problem() ?? (sessions.loaded() ? undefined : sessions.problem())}>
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
      {/* Keyed: every event of a working agent announces its task again, and a row drawn again
          would lose its open card and what the pointer rests on. */}
      <For each={list().groups} keyed={(entry) => entry.group}>
        {(entry) => (
          <SubSection
            title={GROUP_LABEL[entry().group]}
            count={entry().tasks.length}
            dot={
              entry().group === "needs-you"
                ? { color: STATE_LOOK.question.color, label: "Something waits for you" }
                : undefined
            }
            open={!ui.isFolded(groupKey(entry().group))}
            onToggle={() => ui.toggleFold(groupKey(entry().group))}
          >
            <For each={entry().tasks} keyed={(session) => session.id}>
              {(session) => (
                <TaskRow session={session()} onArchive={actions.archive} onPin={actions.pin} />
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
              <div
                class={[
                  "flex items-center gap-2 border-t border-divider bg-panel pr-2 pl-3 desk:border-t-0 desk:bg-transparent",
                  { [`${SELECTED} desk:bg-selected`]: open(session) },
                ]}
              >
                <a
                  href={taskHref(session.id, "flow", address())}
                  aria-current={open(session) ? "page" : undefined}
                  title={session.title}
                  class="flex min-h-11 min-w-0 flex-1 items-center py-2 text-muted hover:text-text desk:min-h-0 desk:py-1"
                >
                  <span class="min-w-0 truncate">{session.title}</span>
                </a>
                <Button size="small" onClick={() => actions.unarchive(session)}>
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
      <ArchiveDialog actions={actions} />
    </Section>
  );
}
