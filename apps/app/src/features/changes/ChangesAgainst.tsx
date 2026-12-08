import type { RepoChanges } from "@calin/client/gen/RepoChanges";
import { Show } from "solid-js";

/**
 * What a repo's changes are measured against: the branch its pull request targets, or the one it
 * would target. Nothing when the server measured against the commit the session started from.
 */
export function ChangesAgainst(props: {
  repo: Pick<RepoChanges, "target" | "pull_request"> | undefined;
  class?: string;
}) {
  return (
    <Show when={props.repo?.target}>
      {(target) => (
        <span class={`text-small text-muted ${props.class ?? ""}`}>
          Changes against <span class="font-code text-text">{target()}</span>
          {props.repo?.pull_request === undefined ? " (no pull request yet)" : ""}
        </span>
      )}
    </Show>
  );
}
