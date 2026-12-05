// What "Open draft pull requests" shows of a ship it started (`POST /sessions/{id}/ship`): for
// each repo the task writes to, its pull request, why it failed, or that it is on its way. The
// ship answers at once and goes on in the background; what it does arrives as session events.
import type { PullRequest } from "@calin/client/gen/PullRequest";
import type { TranscriptEntry } from "@calin/client/sessionView";

/** A repo the task writes to, and whether it has changes to ship. */
export type ShipRepo = { id: string; name: string; changed: boolean };

export type ShipLine =
  | { repo: string; kind: "opened"; pull: PullRequest }
  | { repo: string; kind: "failed"; text: string }
  | { repo: string; kind: "pending" };

export type ShipOutcome = {
  lines: ShipLine[];
  /** Failures that name no repo of the task: "nothing to ship". */
  others: string[];
};

/**
 * The ship's failures among the session's errors since `from` (the transcript's length when the
 * user clicked). The server names the repo only in the text of its `error` event (delivery.rs:
 * "could not ship <repo>: <step> failed: <why>", or "nothing to ship: …"), so these words are
 * the one place that ties a failure to a repo.
 */
export function shipFailures(entries: readonly TranscriptEntry[], from: number): string[] {
  return entries
    .slice(from)
    .flatMap((entry) =>
      entry.kind === "error" &&
      (entry.message.startsWith("could not ship ") || entry.message.startsWith("nothing to ship"))
        ? [entry.message]
        : [],
    );
}

const failureOf = (repo: ShipRepo, failures: readonly string[]): string | undefined =>
  failures.findLast((text) => text.startsWith(`could not ship ${repo.name}: `));

/**
 * One line per repo: a failure of this ship first, else its pull request, else, while this ship
 * runs and the repo has changes, that it is on its way. A repo with neither shows nothing.
 */
export function shipOutcome(
  repos: readonly ShipRepo[],
  pulls: readonly PullRequest[],
  failures: readonly string[],
  started: boolean,
): ShipOutcome {
  const others = failures.filter((text) => !repos.some((repo) => failureOf(repo, [text])));
  const lines = repos.flatMap((repo): ShipLine[] => {
    const failed = failureOf(repo, failures);
    if (failed !== undefined) return [{ repo: repo.name, kind: "failed", text: failed }];
    const pull = pulls.find((one) => one.session_repo_id === repo.id);
    if (pull !== undefined) return [{ repo: repo.name, kind: "opened", pull }];
    if (started && repo.changed && others.length === 0) {
      return [{ repo: repo.name, kind: "pending" }];
    }
    return [];
  });
  return { lines, others };
}
