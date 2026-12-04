import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import { For, Show, useContext } from "solid-js";
import { href } from "../../app/address";
import { FormFactorContext } from "../../app/formFactor";
import { CiTag } from "../../ui/CiTag";
import { Chip } from "../../ui/Chip";
import { Section } from "../../ui/Section";
import { Tooltip } from "../../ui/Tooltip";
import { AppDataContext } from "../../app/data";
import { Deployed, RepoName, StateChip, TaskLink } from "./Chips";
import { Cell, Grid, GridRow } from "./Grid";
import { REVIEW_LOOK, previewParam } from "./model";
import type { WorkStore } from "./work";

const COLUMNS = "56px minmax(0,1fr) 88px 120px 128px 200px 112px";

/** The text of a list that has no row: loading, an error, or nothing. */
export function ListNote(props: { loading: boolean; error?: string; empty: string }) {
  return (
    <Show
      when={props.error === undefined}
      fallback={
        <p role="alert" class="m-0 px-4 py-3 text-error">
          {props.error}
        </p>
      }
    >
      <p class="m-0 px-4 py-3 text-muted">{props.loading ? "Loading…" : props.empty}</p>
    </Show>
  );
}

/** One pull request's CI in the table: the mark alone, and the failing check's name. */
function Ci(props: { pull: WorkPullRequest; work: WorkStore }) {
  return (
    <Show
      when={props.pull.checks !== "none"}
      fallback={
        <Tooltip text="No check reported">
          <span class="text-muted">—</span>
        </Tooltip>
      }
    >
      <CiTag compact state={props.pull.checks} note={props.work.failingCheck(props.pull)} />
    </Show>
  );
}

const previewHref = (work: WorkStore, pull: WorkPullRequest): string =>
  href({
    view: "github",
    list: "pulls",
    preview: previewParam(work.repoKey(pull), pull.number),
  });

/** The pull requests on the desk: repo, title, state, CI, review, task, deployed. */
function PullRequestsTable(props: { pulls: readonly WorkPullRequest[]; work: WorkStore }) {
  return (
    <Grid label="Pull requests">
      <GridRow columns={COLUMNS} head>
        <Cell head>Repo</Cell>
        <Cell head>Pull request</Cell>
        <Cell head>State</Cell>
        <Cell head>CI</Cell>
        <Cell head>Review</Cell>
        <Cell head>Task</Cell>
        <Cell head>Deployed</Cell>
      </GridRow>
      <For each={props.pulls}>
        {(pull) => (
          <GridRow columns={COLUMNS}>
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
              <Ci pull={pull} work={props.work} />
            </Cell>
            <Cell>
              <span style={{ color: REVIEW_LOOK[pull.review].color }}>
                {REVIEW_LOOK[pull.review].label}
              </span>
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
          <span class="text-small">
            <TaskLink sessions={pull.sessions} />
          </span>
        </div>
      )}
    </For>
  );
}

/** The pull requests of every repo: a table on the desk, a foldable section on a phone. */
export function PullRequestsList(props: { work: WorkStore }) {
  const { ui } = useContext(AppDataContext);
  const { desk } = useContext(FormFactorContext);
  const pulls = () => props.work.pulls();
  const note = () => (
    <ListNote
      loading={pulls() === undefined}
      error={pulls() === undefined ? props.work.error() : undefined}
      empty="No open pull request."
    />
  );
  return (
    <Show
      when={desk()}
      fallback={
        <Section
          title="Pull requests"
          count={pulls()?.length}
          open={!ui.isFolded("github:pulls")}
          onToggle={() => ui.toggleFold("github:pulls")}
        >
          <Show when={(pulls()?.length ?? 0) > 0} fallback={note()}>
            <PullRequestCards pulls={pulls() ?? []} work={props.work} />
          </Show>
        </Section>
      }
    >
      <Show when={(pulls()?.length ?? 0) > 0} fallback={note()}>
        <PullRequestsTable pulls={pulls() ?? []} work={props.work} />
      </Show>
    </Show>
  );
}
