import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import { For, Show } from "solid-js";
import { href } from "../../app/address";
import { CiTag } from "../../ui/CiTag";
import { Chip } from "../../ui/Chip";
import { CiCell, Deployed, RepoName, StateChip, TaskLink, When } from "./Chips";
import { Cell, Grid, GridRow, type GridColumn } from "../../ui/Grid";
import type { SortKeys } from "../../ui/sort";
import { WorkList, useSort } from "./WorkList";
import { CHECK_ORDER, PULL_STATE_ORDER, REVIEW_LOOK, REVIEW_ORDER, previewParam } from "./model";
import type { WorkStore } from "./work";

const COLUMNS: readonly GridColumn[] = [
  { head: "Repo", width: 72, sortable: true },
  { head: "Pull request", width: "fluid", sortable: true },
  { head: "State", width: 64, sortable: true },
  { head: "CI", width: 72, sortable: true },
  { head: "Review", width: 76, sortable: true },
  { head: "Created", width: 72, sortable: true },
  { head: "Updated", width: 72, sortable: true },
  { head: "Task", width: 56, sortable: true },
  { head: "Deployed", width: 88 },
];

/** What each sortable column orders by, keyed by its header. */
const sortKeys = (work: WorkStore): SortKeys<WorkPullRequest> => ({
  Repo: (pull) => work.repoName(pull),
  "Pull request": (pull) => pull.title,
  State: (pull) => PULL_STATE_ORDER.indexOf(pull.state),
  CI: (pull) => CHECK_ORDER.indexOf(pull.checks),
  Review: (pull) => REVIEW_ORDER.indexOf(pull.review),
  Created: (pull) => pull.created_at,
  Updated: (pull) => pull.updated_at,
  Task: (pull) => pull.sessions.length,
});

const previewHref = (work: WorkStore, pull: WorkPullRequest): string =>
  href({
    view: "github",
    list: "pulls",
    preview: previewParam(work.repoKey(pull), pull.number),
  });

/** The pull requests on the desk: repo, title, state, CI, review, task, deployed. */
function PullRequestsTable(props: { pulls: readonly WorkPullRequest[]; work: WorkStore }) {
  const order = useSort("pulls");
  return (
    <Grid label="Pull requests" table="pulls" columns={COLUMNS} order={order} fluidMin={160}>
      <For each={props.pulls}>
        {(pull) => (
          <GridRow>
            <Cell>
              <RepoName name={props.work.repoName(pull)} />
            </Cell>
            <Cell>
              <a href={previewHref(props.work, pull)}>{pull.title}</a>{" "}
              <span class="text-muted">#{pull.number}</span>
            </Cell>
            <Cell>
              <StateChip state={pull.state} />
            </Cell>
            <Cell>
              <CiCell state={pull.checks} note={props.work.failingCheck(pull)} />
            </Cell>
            <Cell>
              <span style={{ color: REVIEW_LOOK[pull.review].color }}>
                {REVIEW_LOOK[pull.review].label}
              </span>
            </Cell>
            <Cell>
              <When at={pull.created_at} />
            </Cell>
            <Cell>
              <When at={pull.updated_at} />
            </Cell>
            <Cell>
              <TaskLink sessions={pull.sessions} />
            </Cell>
            <Cell>
              <Deployed repoId={pull.repo_id} number={pull.number} />
            </Cell>
          </GridRow>
        )}
      </For>
    </Grid>
  );
}

/** The pull requests on a phone: one card each, tapped to preview. */
function PullRequestCards(props: { pulls: readonly WorkPullRequest[]; work: WorkStore }) {
  return (
    <For each={props.pulls}>
      {(pull) => (
        <div class="flex flex-col gap-2 border-t border-divider px-3 py-3">
          <a href={previewHref(props.work, pull)} class="flex items-baseline gap-2 text-text">
            <RepoName name={props.work.repoName(pull)} />
            <span class="min-w-0 flex-1">{pull.title}</span>
            <span class="text-small text-muted">#{pull.number}</span>
          </a>
          <span class="flex flex-wrap items-center gap-2">
            <StateChip state={pull.state} />
            <CiTag state={pull.checks} />
            <Show when={pull.review !== "none"}>
              <Chip color={REVIEW_LOOK[pull.review].color}>{REVIEW_LOOK[pull.review].label}</Chip>
            </Show>
          </span>
          <span class="text-small text-muted">
            Created <When at={pull.created_at} /> · updated <When at={pull.updated_at} />
          </span>
          <span class="text-small text-muted">
            <Show when={pull.sessions.length > 0} fallback="No task">
              Task: <TaskLink sessions={pull.sessions} />
            </Show>
          </span>
        </div>
      )}
    </For>
  );
}

/** The pull requests of every repo: a table on the desk, a foldable section on a phone. */
export function PullRequestsList(props: { work: WorkStore }) {
  return (
    <WorkList
      table="pulls"
      title="Pull requests"
      items={props.work.pulls()}
      of={(pull) => pull}
      sortKeys={sortKeys(props.work)}
      columns={COLUMNS}
      work={props.work}
      empty="No open pull request."
      noMatch="No pull request matches."
      drawTable={(pulls) => <PullRequestsTable pulls={pulls} work={props.work} />}
      cards={(pulls) => <PullRequestCards pulls={pulls} work={props.work} />}
    />
  );
}
