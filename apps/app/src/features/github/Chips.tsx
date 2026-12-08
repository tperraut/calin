import type { IssueChoice } from "@calin/client/gen/IssueChoice";
import type { IssueState } from "@calin/client/gen/IssueState";
import type { LinkedSession } from "@calin/client/gen/LinkedSession";
import type { PullRequestState } from "@calin/client/gen/PullRequestState";
import { Show, useContext } from "solid-js";
import { taskHref } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { useAddress } from "../../app/useAddress";
import { taskStateOf } from "../../model/task";
import type { CheckState } from "@calin/client/gen/CheckState";
import { Chip } from "../../ui/Chip";
import { CiTag } from "../../ui/CiTag";
import { IconButton } from "../../ui/IconButton";
import { StateLabel } from "../../ui/StateIcon";
import { Tooltip } from "../../ui/Tooltip";
import { DEPLOYMENTS_UNAVAILABLE, deployedOf } from "../../model/deployments";
import { CHOICE_COLOR, ISSUE_LOOK, PULL_LOOK, agoOf, firstTask } from "./model";

/** Opens a pull request or an issue on GitHub itself, in a new tab, without the preview. */
export function OpenOnGitHub(props: { pull: { number: number; url: string } }) {
  return (
    <IconButton
      icon="openExternal"
      size={14}
      label={`Open #${props.pull.number} on GitHub`}
      href={props.pull.url}
      external
    />
  );
}

/**
 * A pull request's or an issue's state, in GitHub's colour: a chip, or with `plain` its word
 * alone where a chip would crowd a line (a card, a table cell).
 */
export function StateChip(props: { state: PullRequestState | IssueState; plain?: boolean }) {
  const look = () =>
    props.state === "open" || props.state === "closed"
      ? ISSUE_LOOK[props.state]
      : PULL_LOOK[props.state];
  return (
    <Show when={props.plain === true} fallback={<Chip color={look().color}>{look().label}</Chip>}>
      <span style={{ color: look().color }}>{look().label}</span>
    </Show>
  );
}

/**
 * A project's status or priority as GitHub's project tables show it: a chip in the option's
 * colour, the neutral chip when it has none. No value is `none` in muted text, not a chip.
 */
export function ChoiceChip(props: { choice?: IssueChoice; none?: string }) {
  return (
    <Show when={props.choice} fallback={<span class="text-muted">{props.none ?? "None"}</span>}>
      {(choice) => (
        <Chip
          fit
          title={choice().name}
          tint={choice().color !== undefined}
          color={choice().color === undefined ? undefined : CHOICE_COLOR[choice().color!]}
        >
          {choice().name}
        </Chip>
      )}
    </Show>
  );
}

/** The repo's short name, in code type. */
export function RepoName(props: { name: string }) {
  return (
    <span title={props.name} class="block truncate font-code text-mono">
      {props.name}
    </span>
  );
}

/**
 * The task linked to an item: its title as a link that opens it, and with `showState` its
 * state under it. The task's own state comes from the task list; a task not read yet shows
 * its title only.
 */
export function TaskLink(props: { sessions: readonly LinkedSession[]; showState?: boolean }) {
  const { sessions } = useContext(AppDataContext);
  const address = useAddress();
  const first = () => firstTask(props.sessions);
  const root = (link: LinkedSession) => sessions.get(link.session_id)?.root_session_id;
  return (
    <Show when={first()} fallback={<span class="text-muted">No task</span>}>
      {(task) => {
        const id = () => root(task().session) ?? task().session.session_id;
        const known = () => sessions.get(id());
        return (
          <span class="flex min-w-0 flex-col">
            <a href={taskHref(id(), "flow", address())} class="min-w-0">
              {task().session.title}
              <Show when={task().more > 0}>
                <span class="text-muted"> +{task().more}</span>
              </Show>
            </a>
            <Show when={props.showState === true ? known() : undefined}>
              {(session) => <StateLabel state={taskStateOf(session())} class="text-small" />}
            </Show>
          </span>
        );
      }}
    </Show>
  );
}

/** Where a pull request is deployed; an honest dash, with the reason, while the server cannot say. */
export function Deployed(props: { repoId: string; number: number }) {
  return (
    <Show
      when={deployedOf({ repo_id: props.repoId, number: props.number })}
      fallback={
        <Tooltip text={DEPLOYMENTS_UNAVAILABLE}>
          <span class="text-muted">
            <span aria-hidden="true">—</span>
            <span class="sr-only">{DEPLOYMENTS_UNAVAILABLE}</span>
          </span>
        </Tooltip>
      }
    >
      {(text) => <span class="text-muted">{text()}</span>}
    </Show>
  );
}

/** A pull request's CI in a table cell: the mark alone and the failing check's name; a dash with no check. */
export function CiCell(props: { state: CheckState; note?: string }) {
  return (
    <Show
      when={props.state !== "none"}
      fallback={
        <Tooltip text="No check reported">
          <span class="text-muted">—</span>
        </Tooltip>
      }
    >
      <CiTag compact state={props.state} note={props.note} />
    </Show>
  );
}

/**
 * When something happened, as a few words with the full date on hover; a dash when unknown.
 * `now` moves the clock the words are counted from: a page that refreshes passes its own.
 */
export function When(props: { at: number | undefined; now?: number }) {
  return (
    <Show when={props.at} fallback={<span class="text-muted">—</span>}>
      {(at) => (
        <span
          class="text-muted"
          title={new Date(at()).toISOString().slice(0, 16).replace("T", " ")}
        >
          {agoOf(at(), props.now)}
        </span>
      )}
    </Show>
  );
}
