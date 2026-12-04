import type { LinkOrigin } from "@calin/client/gen/LinkOrigin";
import type { PullRequest } from "@calin/client/gen/PullRequest";
import type { Session } from "@calin/client/gen/Session";
import type { SessionRepo } from "@calin/client/gen/SessionRepo";
import type { WorkLink } from "@calin/client/gen/WorkLink";
import type { WorkRef } from "@calin/client/gen/WorkRef";

// A session's links to issues and pull requests, folded from its events the
// way the server's projection does (GitHub work spec, section 1).

type Item = Pick<WorkRef, "repo_id" | "kind" | "number">;

export const sameItem = (a: Item, b: Item): boolean =>
  a.repo_id === b.repo_id && a.kind === b.kind && a.number === b.number;

/** A link a `work_linked` event makes; one that exists already stays as it is. */
export function addLink(links: readonly WorkLink[], link: WorkLink): readonly WorkLink[] {
  return links.some((one) => sameItem(one, link)) ? links : [...links, link];
}

/** `work_unlinked` removes only what the user or a branch linked. */
export function removeLink(links: readonly WorkLink[], item: Item): readonly WorkLink[] {
  return links.filter(
    (one) => !(sameItem(one, item) && (one.origin === "user" || one.origin === "branch")),
  );
}

/** A pull request the session opened or updated: linked as `opened`, whatever linked it before. */
export function linkOpened(
  links: readonly WorkLink[],
  sessionId: string,
  pullRequest: PullRequest,
  repos: readonly SessionRepo[],
  ts: number,
): readonly WorkLink[] {
  const repo = repos.find((one) => one.id === pullRequest.session_repo_id);
  if (!repo) return links;
  const item = { repo_id: repo.repo_id, kind: "pull_request", number: pullRequest.number } as const;
  const before = links.find((one) => sameItem(one, item));
  const link: WorkLink = {
    session_id: sessionId,
    ...item,
    url: pullRequest.url,
    title: pullRequest.title,
    origin: "opened",
    branch: repo.branch,
    linked_at: before?.linked_at ?? ts,
  };
  return before ? links.map((one) => (sameItem(one, item) ? link : one)) : [...links, link];
}

/** The issue the session was started from, as its first link. */
export function startedFrom(session: Session): WorkLink | undefined {
  const issue = session.issue;
  if (!issue) return undefined;
  return {
    session_id: session.id,
    repo_id: issue.repo_id,
    kind: "issue",
    number: issue.number,
    url: issue.url,
    title: issue.title,
    origin: "started_from",
    branch: null,
    linked_at: session.created_at,
  };
}

/**
 * The session's links: what its events say once they are all applied, else
 * what the server last answered. The issue it started from comes first and is
 * never linked twice.
 */
export function sessionLinks(
  session: Session | undefined,
  folded: readonly WorkLink[],
  served: readonly WorkLink[],
  synced: boolean,
): readonly WorkLink[] {
  if (!synced || !session) return served;
  const own = startedFrom(session);
  if (!own) return folded;
  return [own, ...folded.filter((one) => !sameItem(one, own))];
}

/** "#12" with what it is, for a chip's name. */
export function linkWords(link: WorkLink): string {
  const what = link.kind === "issue" ? "Issue" : "Pull request";
  return `${what} #${link.number}: ${link.title}`;
}

/** How a link came to be, in a few words. */
export const originWords: Record<LinkOrigin, string> = {
  started_from: "started from it",
  opened: "opened it",
  branch: "on its branch",
  user: "linked by hand",
  impact: "impact report",
};

/** Only what the user or a branch linked can be unlinked (GitHub work spec, section 1). */
export const canUnlink = (origin: LinkOrigin): boolean => origin === "user" || origin === "branch";
