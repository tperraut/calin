// What a row of the archived list says about a task: its repos and its pull requests in a few
// words. Pure; the page only draws it.
import type { Session } from "@calin/client/gen/Session";

/** The repos a task attached, by name, in order. */
export const repoNames = (session: Session): string =>
  session.attached_repos.map((repo) => repo.name).join(", ");

/**
 * The pull requests linked to the task in short: the first one, and how many more there are. A
 * repo the task attached is named as the task names it; `nameOf` names any other.
 */
export function pullSummary(session: Session, nameOf: (repoId: string) => string): string {
  const [first, ...more] = session.linked_pull_requests;
  if (first === undefined) return "No pull request";
  const attached = session.attached_repos.find((repo) => repo.repo_id === first.repo_id);
  const counted = more.length > 0 ? ` · +${more.length} more` : "";
  return `${attached?.name ?? nameOf(first.repo_id)} #${first.number} · linked${counted}`;
}
