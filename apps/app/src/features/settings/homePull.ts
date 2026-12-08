// What Settings says of the home repo's last pull (workspace spec, section 8).
import type { HomePull } from "@calin/client/gen/HomePull";
import type { HomePullKind } from "@calin/client/gen/HomePullKind";

/** How each outcome that is not a success is introduced; a success has no line of its own. */
const PROBLEM: Readonly<Partial<Record<HomePullKind, string>>> = {
  nothing_to_pull: "Nothing to pull",
  conflict: "Conflict",
  failed: "Failed",
};

/** The last attempt when it did not end well: "Conflict: …", "Failed: …"; `undefined` otherwise. */
export function pullProblem(pull: HomePull): string | undefined {
  const outcome = pull.outcome;
  if (outcome === null) return undefined;
  const head = PROBLEM[outcome.kind];
  if (head === undefined) return undefined;
  return outcome.message === null || outcome.message === "" ? head : `${head}: ${outcome.message}`;
}

/** Whether the problem is one to act on (red) or only a reason there was nothing to do (muted). */
export const pullNeedsAction = (pull: HomePull): boolean =>
  pull.outcome?.kind === "conflict" || pull.outcome?.kind === "failed";
