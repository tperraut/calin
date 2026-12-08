import type { WorkIssue } from "@calin/client/gen/WorkIssue";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import { For, Show } from "solid-js";
import { href } from "../../app/address";
import { Button } from "../../ui/Button";
import { Chip } from "../../ui/Chip";
import { CiTag } from "../../ui/CiTag";
import { IconButton } from "../../ui/IconButton";
import { ChoiceChip, RepoName, StateChip, TaskLink, When } from "./Chips";
import { WorkList, useSort } from "./WorkList";
import { Grid, GridRow, type GridColumn } from "../../ui/Grid";
import type { SortKeys } from "../../ui/sort";
import { choiceKey, linkedPulls, previewParam } from "./model";
import { ProjectNotice } from "./ProjectNotice";
import type { WorkStore } from "./work";

/** The repo's name, after the New task icon of the row (16 px and its gap). */
const REPO_COLUMN: GridColumn = { head: "Repo", width: 96, sortable: true };

const DATA_COLUMNS: readonly GridColumn[] = [
  { head: "Issue", width: "fluid", sortable: true },
  { head: "State", width: 64, sortable: true },
  { head: "Label", width: 96, sortable: true },
  { head: "Created", width: 72, sortable: true },
  { head: "Updated", width: 72, sortable: true },
  { head: "Pull requests", width: 64, sortable: true, cellClass: "flex flex-col gap-1" },
  { head: "Task", width: 56, sortable: true },
];

/** Only when the settings name a GitHub project the server could read. */
const PRIORITY_COLUMN: GridColumn = { head: "Priority", width: 80, sortable: true };
const PROJECT_COLUMNS: readonly GridColumn[] = [
  { head: "Status", width: 96, sortable: true },
  { head: "Sprint", width: 88, sortable: true },
];

/** Priority is the second column, right after the repo, when a project is readable. */
const columnsOf = (work: WorkStore): readonly GridColumn[] => [
  REPO_COLUMN,
  ...(work.projectFields() ? [PRIORITY_COLUMN] : []),
  ...DATA_COLUMNS,
  ...(work.projectFields() ? PROJECT_COLUMNS : []),
];

/** The pull requests loaded on the page that are tied to the issue. */
const pullsOf = (work: WorkStore, item: WorkIssue): WorkPullRequest[] =>
  linkedPulls(item, work.repoKey(item), work.pulls() ?? []);

/** What each sortable column orders by, keyed by its header. */
const sortKeys = (work: WorkStore): SortKeys<WorkIssue> => ({
  Repo: (item) => work.repoName(item),
  Issue: (item) => item.issue.title,
  State: (item) => item.issue.state,
  Label: (item) => item.issue.labels.join(", ") || undefined,
  Created: (item) => item.issue.created_at,
  Updated: (item) => item.issue.updated_at,
  "Pull requests": (item) => pullsOf(work, item).length,
  Task: (item) => item.sessions.length,
  // Sprints go by their start date; statuses and priorities by their place in the project's
  // options (the board's order), or their name when the server could not read it.
  Status: (item) => choiceKey(item.status),
  Sprint: (item) => item.sprint?.start_date,
  Priority: (item) => choiceKey(item.priority),
});

/** The address that opens the new-task form with this issue's link in its text. */
export const startFromIssue = (issue: WorkIssue["issue"]): string =>
  href({ view: "new", text: `${issue.url}\n` });

/**
 * "Start a task" for an issue with no task, "New task" for one that has one already; `long` is
 * the preview's wording: "Start a task from this issue".
 */
export function StartButton(props: {
  issue: WorkIssue["issue"];
  hasTask: boolean;
  long?: boolean;
}) {
  return (
    <Button size={props.long === true ? "normal" : "small"} href={startFromIssue(props.issue)}>
      {startLabel(props.hasTask, props.long === true)}
    </Button>
  );
}

/**
 * What starting a task from an issue is called: "Start a task", or "New task" when the issue has
 * one already; `long` adds "from this issue" (the preview's button, the table's icon).
 */
const startLabel = (hasTask: boolean, long: boolean): string => {
  const words = hasTask ? "New task" : "Start a task";
  return long ? `${words} from this issue` : words;
};

const issueHref = (work: WorkStore, item: WorkIssue): string =>
  href({
    view: "github",
    list: "issues",
    preview: previewParam(work.repoKey(item), item.issue.number),
  });

/** A linked pull request of an issue: its repo and number, its state and its CI. */
function LinkedPull(props: { pull: WorkPullRequest; work: WorkStore }) {
  return (
    <span class="flex flex-wrap items-center gap-x-2">
      <a
        href={href({
          view: "github",
          list: "pulls",
          preview: previewParam(props.work.repoKey(props.pull), props.pull.number),
        })}
      >
        {props.work.repoName(props.pull)} #{props.pull.number}
      </a>
      <StateChip plain state={props.pull.state} />
      <CiTag compact state={props.pull.checks} />
    </span>
  );
}

function Labels(props: { labels: readonly string[] }) {
  return (
    <span class="flex flex-wrap gap-1">
      <For each={props.labels}>
        {(label) => (
          <Chip fit title={label}>
            {label}
          </Chip>
        )}
      </For>
    </span>
  );
}

function IssuesTable(props: { issues: readonly WorkIssue[]; work: WorkStore }) {
  const order = useSort("issues");
  return (
    <Grid
      label="My issues"
      table="issues"
      columns={columnsOf(props.work)}
      order={order}
      fluidMin={140}
    >
      <For each={props.issues}>
        {(item) => (
          <GridRow
            cells={{
              Repo: () => (
                <span class="flex items-center gap-2">
                  <IconButton
                    icon="newTask"
                    label={startLabel(item.sessions.length > 0, true)}
                    href={startFromIssue(item.issue)}
                  />
                  <span class="min-w-0 flex-1">
                    <RepoName name={props.work.repoName(item)} />
                  </span>
                </span>
              ),
              Priority: () => <ChoiceChip choice={item.priority} />,
              Issue: () => (
                <>
                  <a href={issueHref(props.work, item)}>{item.issue.title}</a>{" "}
                  <span class="text-muted">#{item.issue.number}</span>
                </>
              ),
              State: () => <StateChip state={item.issue.state} />,
              Label: () => <Labels labels={item.issue.labels} />,
              Created: () => <When at={item.issue.created_at} />,
              Updated: () => <When at={item.issue.updated_at} />,
              "Pull requests": () => (
                <For
                  each={pullsOf(props.work, item)}
                  fallback={<span class="text-muted">No pull request</span>}
                >
                  {(pull) => <LinkedPull pull={pull} work={props.work} />}
                </For>
              ),
              Task: () => <TaskLink sessions={item.sessions} showState />,
              Status: () => <ChoiceChip choice={item.status} />,
              Sprint: () => item.sprint?.title ?? <span class="text-muted">None</span>,
            }}
          />
        )}
      </For>
    </Grid>
  );
}

function IssueCards(props: { issues: readonly WorkIssue[]; work: WorkStore }) {
  return (
    <For each={props.issues}>
      {(item) => (
        <div class="flex flex-col gap-2 border-t border-divider px-3 py-3">
          <a href={issueHref(props.work, item)} class="flex items-baseline gap-2 text-text">
            <RepoName name={props.work.repoName(item)} />
            <span class="min-w-0 flex-1">{item.issue.title}</span>
            <span class="text-small text-muted">#{item.issue.number}</span>
          </a>
          <span class="flex flex-wrap items-center gap-2">
            <StateChip state={item.issue.state} />
            <Show when={props.work.projectFields() && item.priority}>
              <ChoiceChip choice={item.priority} />
            </Show>
            <Labels labels={item.issue.labels} />
          </span>
          <Show when={props.work.projectFields()}>
            <span class="flex flex-wrap items-center gap-2 text-small text-muted">
              <ChoiceChip choice={item.status} none="No status" />
              <span>{item.sprint?.title ?? "No sprint"}</span>
            </span>
          </Show>
          <span class="text-small text-muted">
            Created <When at={item.issue.created_at} /> · updated{" "}
            <When at={item.issue.updated_at} />
          </span>
          <span class="flex flex-col gap-1 text-small">
            <For each={pullsOf(props.work, item)}>
              {(pull) => <LinkedPull pull={pull} work={props.work} />}
            </For>
            <TaskLink sessions={item.sessions} showState />
          </span>
          <span>
            <StartButton issue={item.issue} hasTask={item.sessions.length > 0} />
          </span>
        </div>
      )}
    </For>
  );
}

/** The open issues of every repo: a table on the desk, a foldable section on a phone. */
export function IssuesList(props: { work: WorkStore }) {
  return (
    <>
      <Show when={props.work.projectProblem()}>
        {(problem) => <ProjectNotice problem={problem()} />}
      </Show>
      <IssuesWorkList work={props.work} />
    </>
  );
}

function IssuesWorkList(props: { work: WorkStore }) {
  return (
    <WorkList
      table="issues"
      title="My issues"
      items={props.work.issues()}
      of={(item) => item.issue}
      sortKeys={sortKeys(props.work)}
      columns={columnsOf(props.work)}
      work={props.work}
      loadingOthers={props.work.othersLoading()}
      empty="No open issue."
      noMatch="No issue matches."
      drawTable={(issues) => <IssuesTable issues={issues} work={props.work} />}
      cards={(issues) => <IssueCards issues={issues} work={props.work} />}
    />
  );
}
