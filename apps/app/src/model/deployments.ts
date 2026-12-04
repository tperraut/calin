// Deployments, kept in one place because the server has no deployment model yet. Every screen
// that shows "deployed" or a Deploy step asks here; switch these to the server's data when it
// exists (the redesign README lists deployments as "not designed yet").
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";

/** Whether the server tells what is deployed: the pages say "not available yet" until it does. */
export const DEPLOYMENTS_AVAILABLE = false;

/** What a screen says in place of a deployment it cannot know. */
export const DEPLOYMENTS_UNAVAILABLE = "Deployments are not available yet";

/** Where a pull request is deployed, as a few words; `undefined` while the server cannot say. */
export function deployedOf(
  _pullRequest: Pick<WorkPullRequest, "repo_id" | "number">,
): string | undefined {
  return undefined;
}
