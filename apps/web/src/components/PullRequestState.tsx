import { For } from "solid-js";
import type { CheckState } from "../gen/CheckState";
import type { PullRequestState } from "../gen/PullRequestState";
import type { ReviewState } from "../gen/ReviewState";
import { checksAndReviewLooks, pullRequestStateLabel } from "../lib/delivery";
import { Badge } from "./Badge";
import { Icon, type IconName } from "./Icon";

// A pull request's state as GitHub shows it: its icon and word in GitHub's
// color for the state (DESIGN.md "Pull request states"). The one place that
// says a state; checks and review keep the status tones.

const stateIcons: Record<PullRequestState, IconName> = {
  open: "pullRequest",
  draft: "pullRequestDraft",
  merged: "merged",
  closed: "pullRequestClosed",
};

/** The text color of each state. */
export const pullStateText: Record<PullRequestState, string> = {
  open: "text-pr-open",
  draft: "text-pr-draft",
  merged: "text-pr-merged",
  closed: "text-pr-closed",
};

const lookup = <T,>(table: Record<string, T>, state: string): T | undefined => table[state];

export const pullStateIcon = (state: PullRequestState): IconName =>
  lookup(stateIcons, state) ?? "pullRequest";

/** No state, or one a newer server sends, reads in Pencil. */
export const pullStateClass = (state: PullRequestState | undefined): string =>
  lookup(pullStateText, state ?? "") ?? "text-muted";

/** The state's icon and word, inline, in the state's color. */
export function PullStateMark(props: { state: PullRequestState; class?: string }) {
  return (
    <span
      data-pull-state={props.state}
      class={[
        "inline-flex shrink-0 items-center gap-1 font-medium whitespace-nowrap",
        pullStateClass(props.state),
        props.class,
      ]}
    >
      <Icon name={pullStateIcon(props.state)} class="size-3.5" />
      {pullRequestStateLabel(props.state)}
    </span>
  );
}

/** The state as a badge: the mark on a pill, beside the checks and review badges. */
export function PullStateBadge(props: { state: PullRequestState }) {
  return <PullStateMark state={props.state} class="rounded-full bg-sunken px-2 py-0.5 text-xs" />;
}

/** State, then checks and review when something was reported: each one a word, never a color alone. */
export function PullRequestBadges(props: {
  pull: { state: PullRequestState; checks: CheckState; review: ReviewState };
}) {
  return (
    <>
      <PullStateBadge state={props.pull.state} />
      <For each={checksAndReviewLooks(props.pull)}>{(look) => <Badge look={look} />}</For>
    </>
  );
}
