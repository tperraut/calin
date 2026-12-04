import { createSignal, For, Show, useContext } from "solid-js";
import { href, taskHref } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { isTask } from "../../model/task";
import { Button } from "../../ui/Button";
import { Failure } from "../../ui/Failure";
import { Page } from "../../ui/Form";
import { agoOf } from "../github/model";
import { workStoreOf } from "../github/work";
import { useTaskActions } from "../tasks/actions";
import { pullSummary, repoNames } from "./model";

/** The columns of a row on the desk: repos, task, last activity, pull requests, the button. */
const COLUMNS = "desk:grid-cols-[160px_minmax(0,1fr)_128px_200px_96px]";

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
      width="full"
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
        <div
          role="table"
          aria-label="Archived tasks"
          class="overflow-hidden rounded-box border border-line bg-card"
        >
          <div class="flex items-center justify-between gap-2 bg-window px-4 py-3 text-caption uppercase text-muted desk:hidden">
            <span>Archived tasks</span>
            <span>{count()}</span>
          </div>
          <div
            role="row"
            class={[
              "hidden items-center gap-3 px-4 py-2 text-caption uppercase text-muted desk:grid",
              COLUMNS,
            ]}
          >
            <span role="columnheader">Repos</span>
            <span role="columnheader">Task</span>
            <span role="columnheader">Last activity</span>
            <span role="columnheader">Pull requests</span>
            <span role="columnheader" />
          </div>
          <For each={rows()}>
            {(session) => {
              const pulls = () =>
                pullSummary(session, (repoId) =>
                  repoId === undefined ? "Repo unknown" : work.repoName({ repo_id: repoId }),
                );
              const archived = () => session.archived === true;
              return (
                <div
                  role="row"
                  class={[
                    "flex flex-col gap-2 border-t border-line p-4 desk:grid desk:items-center desk:gap-3 desk:py-2",
                    COLUMNS,
                  ]}
                >
                  <span class="flex flex-wrap items-baseline gap-x-2 desk:contents">
                    <span role="cell" class="flex-none font-code text-mono text-muted desk:w-auto">
                      {repoNames(session)}
                    </span>
                    <a
                      role="cell"
                      href={taskHref(session.id)}
                      class="min-w-0 text-text wrap-anywhere hover:text-text"
                    >
                      {session.title}
                    </a>
                  </span>
                  <span class="flex flex-wrap gap-x-2 text-muted desk:contents">
                    <span role="cell">
                      <span class="desk:hidden">Last activity </span>
                      {agoOf(session.updated_at)}
                    </span>
                    <span role="cell" class="desk:hidden" aria-hidden="true">
                      ·
                    </span>
                    <span role="cell" style={{ color: pulls().color }}>
                      {pulls().text}
                    </span>
                  </span>
                  <span role="cell" class="desk:text-right">
                    <Button disabled={!archived()} onClick={() => restore(session.id)}>
                      {archived() ? "Unarchive" : "Unarchived"}
                    </Button>
                  </span>
                </div>
              );
            }}
          </For>
        </div>
      </Show>
      <p class="m-0 text-muted">
        An unarchived task goes back to the Current tasks list with its conversation.
      </p>
    </Page>
  );
}
