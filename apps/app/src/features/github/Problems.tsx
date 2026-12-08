import { For, Show } from "solid-js";
import { groupProblems, groupSummary, limitSummary, type ProblemGroup } from "./problemGroups";
import type { WorkStore } from "./work";

/** A reason that hit several repos: its count and reason on one line, the names in a fold. */
function ProblemLine(props: { group: ProblemGroup }) {
  return (
    <Show
      when={props.group.repos.length > 1}
      fallback={
        <p role="alert" class="m-0 mb-3 text-small text-error">
          {groupSummary(props.group)}
        </p>
      }
    >
      <div role="alert" class="mb-3 text-small text-error">
        <details>
          <summary class="flex min-h-11 cursor-pointer items-center desk:min-h-0">
            {groupSummary(props.group)}
          </summary>
          <p class="m-0 mt-1 text-muted">{props.group.repos.join(", ")}</p>
        </details>
      </div>
    </Show>
  );
}

/**
 * Above the lists: GitHub's hourly limit as one muted line (not an alert: nothing is broken, the
 * lists show what was kept), then the repos that could not be read, grouped by reason.
 */
export function Problems(props: { work: WorkStore }) {
  return (
    <>
      <Show when={props.work.limit()}>
        {(limit) => (
          <p class="m-0 mb-3 text-small text-muted">
            {limitSummary(limit(), props.work.keptAt(), Date.now())}
          </p>
        )}
      </Show>
      <For each={groupProblems(props.work.problems())}>
        {(group) => <ProblemLine group={group} />}
      </For>
    </>
  );
}
