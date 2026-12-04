import { For } from "solid-js";
import type { CheckState } from "@calin/client/gen/CheckState";
import type { IssueState } from "@calin/client/gen/IssueState";
import type { IssueStateReason } from "@calin/client/gen/IssueStateReason";
import type { PullRequestState } from "@calin/client/gen/PullRequestState";
import type { ReviewState } from "@calin/client/gen/ReviewState";
import { checksAndReviewLooks } from "../lib/delivery";
import { Badge } from "./Badge";
import { Icon, type IconName } from "./Icon";

// The state of a pull request or an issue as GitHub shows it: its icon and
// word in GitHub's color for the state (DESIGN.md "GitHub states"). The one
// place that says such a state; checks, review and runs keep the status tones.

/** GitHub's state colors: Primer's fgColor-open, -neutral, -done and -closed. */
export type StateColor = "open" | "neutral" | "done" | "closed";

export type StateLook = {
  /** The state's name in the data, for tests and styles. */
  state: string;
  label: string;
  icon: IconName;
  /** None for a state a newer server sends: it reads in Pencil. */
  color: StateColor | undefined;
};

const pullLooks: Record<PullRequestState, Omit<StateLook, "state">> = {
  open: { label: "Open", icon: "pullRequest", color: "open" },
  draft: { label: "Draft", icon: "pullRequestDraft", color: "neutral" },
  merged: { label: "Merged", icon: "merged", color: "done" },
  closed: { label: "Closed", icon: "pullRequestClosed", color: "closed" },
};

const lookup = <T,>(table: Record<string, T>, key: string): T | undefined => table[key];

/** A pull request's state; one a newer server sends keeps its wire name. */
export const pullStateLook = (state: PullRequestState): StateLook => ({
  state,
  ...(lookup(pullLooks, state) ?? { label: state, icon: "pullRequest", color: undefined }),
});

/**
 * An issue's state: open; closed as not planned; else closed as completed,
 * which is also what a closed issue with no known reason shows.
 */
export function issueStateLook(issue: {
  state: IssueState;
  state_reason?: IssueStateReason | null;
}): StateLook {
  if (issue.state === "open") return { state: "open", label: "Open", icon: "issue", color: "open" };
  if (issue.state !== "closed") {
    return { state: issue.state, label: issue.state, icon: "issue", color: undefined };
  }
  return issue.state_reason === "not_planned"
    ? { state: "not_planned", label: "Not planned", icon: "issueSkipped", color: "neutral" }
    : { state: "closed", label: "Closed", icon: "issueClosed", color: "done" };
}

const colorText: Record<StateColor, string> = {
  open: "text-state-open",
  neutral: "text-state-neutral",
  done: "text-state-done",
  closed: "text-state-closed",
};

/** The text color of a state color; none reads in Pencil. */
export const stateClass = (color: StateColor | undefined): string =>
  color === undefined ? "text-muted" : colorText[color];

/** The state's icon and word, inline, in the state's color. */
export function StateMark(props: { look: StateLook; class?: string }) {
  return (
    <span
      data-state={props.look.state}
      class={[
        "inline-flex shrink-0 items-center gap-1 font-medium whitespace-nowrap",
        stateClass(props.look.color),
        props.class,
      ]}
    >
      <Icon name={props.look.icon} class="size-3.5" />
      {props.look.label}
    </span>
  );
}

/** The state as a badge: the mark on a pill, beside the status badges. */
export function StateBadge(props: { look: StateLook }) {
  return <StateMark look={props.look} class="rounded-full bg-sunken px-2 py-0.5 text-xs" />;
}

/** State, then checks and review when something was reported: each one a word, never a color alone. */
export function PullRequestBadges(props: {
  pull: { state: PullRequestState; checks: CheckState; review: ReviewState };
}) {
  return (
    <>
      <StateBadge look={pullStateLook(props.pull.state)} />
      <For each={checksAndReviewLooks(props.pull)}>{(look) => <Badge look={look} />}</For>
    </>
  );
}
