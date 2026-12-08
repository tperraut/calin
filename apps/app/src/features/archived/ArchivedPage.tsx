import { createSignal, For, Show, useContext } from "solid-js";
import { href, taskHref } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { isTask } from "../../model/task";
import { Button } from "../../ui/Button";
import { Failure } from "../../ui/Failure";
import { Page } from "../../ui/Form";
import type { Session } from "@calin/client/gen/Session";
import { CELL_PAD, Grid, GRID_ROW, RowLines, type GridColumn } from "../../ui/Grid";
import { sorted, useTableSort, type SortKeys } from "../../ui/sort";
import { agoOf } from "../github/model";
import { workStoreOf } from "../github/work";
import { useTaskActions } from "../tasks/actions";
import { pullSummary, repoNames } from "./model";

/** The columns of a row on the desk: repos, task, last activity, pull requests, the button. */
const COLUMNS: readonly GridColumn[] = [
  { head: "Repos", width: 160, sortable: true },
  { head: "Task", width: "fluid", sortable: true },
  { head: "Last activity", width: 128, sortable: true },
  { head: "Pull requests", width: 200, sortable: true },
  { head: "", width: 96 },
];

/**
 * `/archived`: every archived task, newest first, each with Unarchive. An unarchived row stays
 * until the page is left, greyed, so the click shows what it did.
 */
export function ArchivedPage() {
  const { sessions, api } = useContext(AppDataContext);
  const actions = useTaskActions();
  const work = workStoreOf(api);
  const [restored, setRestored] = createSignal<ReadonlySet<string>>(new Set());
  const rows = () =>
    sessions
      .list()
      .filter(
        (session) => isTask(session) && (session.archived === true || restored().has(session.id)),
      )
      .sort((a, b) => b.updated_at - a.updated_at);
  const order = useTableSort();
  const pullsOf = (session: Session) =>
    pullSummary(session, (repoId) =>
      repoId === undefined ? "Repo unknown" : work.repoName({ repo_id: repoId }),
    );
  // `rows` is the default order (newest first); a sort goes over it.
  const keys: SortKeys<Session> = {
    Repos: (session) => repoNames(session) || undefined,
    Task: (session) => session.title,
    "Last activity": (session) => session.updated_at,
    "Pull requests": (session) =>
      session.pull_requests.length + session.linked_pull_requests.length === 0
        ? undefined
        : pullsOf(session).text,
  };
  const count = () => rows().filter((session) => session.archived === true).length;
  const restore = (id: string) => {
    const session = sessions.get(id);
    if (session === undefined) return;
    setRestored((known) => new Set(known).add(id));
    actions.unarchive(session);
  };
  const failed = () => actions.problem() ?? (sessions.loaded() ? undefined : sessions.problem());

  return (
    <Page
      title="Archived tasks"
      actions={<span class="hidden text-muted desk:inline">{count()} archived</span>}
    >
      <Failure message={failed()} />
      <Show
        when={rows().length > 0}
        fallback={
          <p class="m-0 text-muted">
            {sessions.loaded() ? "No archived task." : "Reading the tasks…"}{" "}
            <a href={href({ view: "inbox" })}>Back to the tasks</a>
          </p>
        }
      >
        <Grid label="Archived tasks" table="archived" columns={COLUMNS} order={order}>
          {/* A `header`, so the stripe's count of rows (by tag) does not include it. */}
          <header class="flex items-center justify-between gap-2 bg-window px-4 py-3 text-caption uppercase text-muted desk:hidden">
            <span>Archived tasks</span>
            <span>{count()}</span>
          </header>
          <For each={sorted(rows(), order.sort(), keys)}>
            {(session) => {
              const pulls = () => pullsOf(session);
              const archived = () => session.archived === true;
              return (
                <div
                  role="row"
                  class={[
                    "relative flex flex-col gap-2 border-t border-line p-4 desk:grid desk:items-center desk:gap-0 desk:px-0 desk:py-2",
                    GRID_ROW,
                  ]}
                >
                  <span class="flex flex-wrap items-baseline gap-x-2 desk:contents">
                    <span
                      role="cell"
                      class={["flex-none font-code text-mono text-muted desk:w-auto", CELL_PAD]}
                    >
                      {repoNames(session)}
                    </span>
                    <a
                      role="cell"
                      href={taskHref(session.id)}
                      class={["min-w-0 text-text wrap-anywhere hover:text-text", CELL_PAD]}
                    >
                      {session.title}
                    </a>
                  </span>
                  <span class="flex flex-wrap gap-x-2 text-muted desk:contents">
                    <span role="cell" class={CELL_PAD}>
                      <span class="desk:hidden">Last activity </span>
                      {agoOf(session.updated_at)}
                    </span>
                    <span role="cell" class="desk:hidden" aria-hidden="true">
                      ·
                    </span>
                    <span role="cell" class={CELL_PAD} style={{ color: pulls().color }}>
                      {pulls().text}
                    </span>
                  </span>
                  <span role="cell" class={["desk:text-right", CELL_PAD]}>
                    <Button disabled={!archived()} onClick={() => restore(session.id)}>
                      {archived() ? "Unarchive" : "Unarchived"}
                    </Button>
                  </span>
                  <RowLines />
                </div>
              );
            }}
          </For>
        </Grid>
      </Show>
      <p class="m-0 text-muted">
        An unarchived task goes back to the Current tasks list with its conversation.
      </p>
    </Page>
  );
}
