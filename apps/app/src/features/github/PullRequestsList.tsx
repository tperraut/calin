import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import { For, Show } from "solid-js";
import { href } from "../../app/address";
import { CiTag } from "../../ui/CiTag";
import { Chip } from "../../ui/Chip";
import { CiCell, Deployed, RepoName, StateChip, TaskLink, When } from "./Chips";
import { Cell, Grid, GridRow, type GridColumn } from "./Grid";
import { WorkList } from "./WorkList";
import { REVIEW_LOOK, previewParam } from "./model";
import type { WorkStore } from "./work";

const COLUMNS: readonly GridColumn[] = [
  { head: "Repo", width: 56 },
  { head: "Pull request", width: "fluid" },
  { head: "State", width: 88 },
  { head: "CI", width: 120 },
  { head: "Review", width: 128 },
  { head: "Created", width: 88 },
  { head: "Updated", width: 88 },
  { head: "Task", width: 200 },
  { head: "Deployed", width: 112 },
];

const previewHref = (work: WorkStore, pull: WorkPullRequest): string =>
  href({
    view: "github",
    list: "pulls",
    preview: previewParam(work.repoKey(pull), pull.number),
  });

/** The pull requests on the desk: repo, title, state, CI, review, task, deployed. */
function PullRequestsTable(props: { pulls: readonly WorkPullRequest[]; work: WorkStore }) {
  return (
    <Grid label="Pull requests" table="pulls" columns={COLUMNS}>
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
      work={props.work}
      empty="No open pull request."
      noMatch="No pull request matches."
      drawTable={(pulls) => <PullRequestsTable pulls={pulls} work={props.work} />}
      cards={(pulls) => <PullRequestCards pulls={pulls} work={props.work} />}
    />
  );
}
