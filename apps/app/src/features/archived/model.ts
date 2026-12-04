// What a row of the archived list says about a task: its repos and its pull requests in a few
// words. Pure; the page only draws it.
import type { Session } from "@calin/client/gen/Session";
import { PULL_LOOK } from "../github/model";

/** The repos a task attached, by name, in order. */
export const repoNames = (session: Session): string =>
  session.attached_repos.map((repo) => repo.name).join(", ");

/**
 * The task's pull requests in short: the first one, with its state when the task opened it (a
 * linked one has no stored state), and how many more there are. A repo the task attached is
 * named as the task names it; `nameOf` names any other.
 */
export function pullSummary(
  session: Session,
  nameOf: (repoId: string | undefined) => string,
): { text: string; color?: string } {
  const first = session.pull_requests[0] ?? session.linked_pull_requests[0];
  if (first === undefined) return { text: "No pull request" };
  const total = session.pull_requests.length + session.linked_pull_requests.length;
  const more = total > 1 ? ` · +${total - 1} more` : "";
  const look = "state" in first ? PULL_LOOK[first.state] : undefined;
  const attached = session.attached_repos.find((repo) => repo.repo_id === first.repo_id);
  return {
    text: `${attached?.name ?? nameOf(first.repo_id)} #${first.number} · ${look?.label ?? "linked"}${more}`,
    color: look?.color,
  };
}
