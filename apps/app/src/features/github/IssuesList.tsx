import type { WorkIssue } from "@calin/client/gen/WorkIssue";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import { For } from "solid-js";
import { href } from "../../app/address";
import { Button } from "../../ui/Button";
import { Chip } from "../../ui/Chip";
import { CiTag } from "../../ui/CiTag";
import { RepoName, StateChip, TaskLink, When } from "./Chips";
import { WorkList } from "./WorkList";
import { Cell, Grid, GridRow } from "./Grid";
import { linkedPulls, previewParam } from "./model";
import type { WorkStore } from "./work";

const COLUMNS = "48px minmax(0,1fr) 72px 104px 88px 88px 176px 216px 136px";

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
      {props.long === true
        ? "Start a task from this issue"
        : props.hasTask
          ? "New task"
          : "Start a task"}
    </Button>
  );
}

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
      <For each={props.labels}>{(label) => <Chip>{label}</Chip>}</For>
    </span>
  );
}

function IssuesTable(props: { issues: readonly WorkIssue[]; work: WorkStore }) {
  return (
    <Grid label="My issues">
      <GridRow columns={COLUMNS} head>
        <Cell head>Repo</Cell>
        <Cell head>Issue</Cell>
        <Cell head>State</Cell>
        <Cell head>Label</Cell>
        <Cell head>Created</Cell>
        <Cell head>Updated</Cell>
        <Cell head>Pull requests</Cell>
        <Cell head>Task</Cell>
        <Cell head>Action</Cell>
      </GridRow>
      <For each={props.issues}>
        {(item) => (
          <GridRow columns={COLUMNS}>
            <Cell>
              <RepoName name={props.work.repoName(item)} />
            </Cell>
            <Cell>
              <a href={issueHref(props.work, item)}>{item.issue.title}</a>{" "}
              <span class="text-muted">#{item.issue.number}</span>
            </Cell>
            <Cell>
              <StateChip state={item.issue.state} />
            </Cell>
            <Cell>
              <Labels labels={item.issue.labels} />
            </Cell>
            <Cell>
              <When at={item.issue.created_at} />
            </Cell>
            <Cell>
              <When at={item.issue.updated_at} />
            </Cell>
            <Cell class="flex flex-col gap-1">
              <For
                each={linkedPulls(item, props.work.pulls() ?? [])}
                fallback={<span class="text-muted">No pull request</span>}
              >
                {(pull) => <LinkedPull pull={pull} work={props.work} />}
              </For>
            </Cell>
            <Cell>
              <TaskLink sessions={item.sessions} showState />
            </Cell>
            <Cell>
              <StartButton issue={item.issue} hasTask={item.sessions.length > 0} />
            </Cell>
          </GridRow>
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
            <Labels labels={item.issue.labels} />
          </span>
          <span class="text-small text-muted">
            Created <When at={item.issue.created_at} /> · updated{" "}
            <When at={item.issue.updated_at} />
          </span>
          <span class="flex flex-col gap-1 text-small">
            <For each={linkedPulls(item, props.work.pulls() ?? [])}>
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
    <WorkList
      table="issues"
      title="My issues"
      items={props.work.issues()}
      of={(item) => item.issue}
      work={props.work}
      empty="No open issue."
      noMatch="No issue matches."
      drawTable={(issues) => <IssuesTable issues={issues} work={props.work} />}
      cards={(issues) => <IssueCards issues={issues} work={props.work} />}
    />
  );
}
