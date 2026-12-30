import { For, Show } from "solid-js";
import { useNow } from "../../app/useNow";
import {
  groupProblems,
  groupSummary,
  limitSummary,
  readSummary,
  type ProblemGroup,
} from "./problemGroups";
import type { WorkStore } from "./work";

const CLOCK_MS = 10_000;

/** A reason that hit several repos: its count and reason on one line, the names in a fold. */
function ProblemLine(props: { group: ProblemGroup; now: number }) {
  return (
    <Show
      when={props.group.repos.length > 1}
      fallback={
        <p role="alert" class="m-0 mb-3 text-small text-error">
          {groupSummary(props.group, props.now)}
        </p>
      }
    >
      <div role="alert" class="mb-3 text-small text-error">
        <details>
          <summary class="flex min-h-11 cursor-pointer items-center desk:min-h-0">
            {groupSummary(props.group, props.now)}
          </summary>
          <p class="m-0 mt-1 text-muted">{props.group.repos.join(", ")}</p>
        </details>
      </div>
    </Show>
  );
}

/**
 * Above the lists: when they were read and are read again, or GitHub's hourly limit, as one muted
 * line (not an alert: nothing is broken, the lists show what was kept), then what could not be
 * read, grouped by reason. `list` is the one on screen; without it, both are.
 */
export function Problems(props: { work: WorkStore; list?: "issues" | "pulls" }) {
  const [now] = useNow(CLOCK_MS);
  const times = () => props.work.readTimes(props.list);
  return (
    <>
      <Show when={props.work.limit() === undefined && times()}>
        {(read) => <p class="m-0 mb-3 text-small text-muted">{readSummary(read(), now())}</p>}
      </Show>
      <Show when={props.work.limit()}>
        {(limit) => (
          <p class="m-0 mb-3 text-small text-muted">{limitSummary(limit(), times(), now())}</p>
        )}
      </Show>
      <Show
        when={
          props.work.issues() !== undefined &&
          props.work.pulls() !== undefined &&
          props.work.error()
        }
      >
        {(error) => (
          <p role="alert" class="m-0 mb-3 text-small text-error">
            The lists could not be refreshed: {error()}
          </p>
        )}
      </Show>
      <For each={groupProblems(props.work.problems())}>
        {(group) => <ProblemLine group={group} now={now()} />}
      </For>
    </>
  );
}
