import { describe, expect, it } from "vite-plus/test";
import type { WorkLink } from "@calin/client/gen/WorkLink";
import { makePullRequest, makeSession, makeSessionRepo } from "../test/fakes";
import { addLink, linkOpened, linkWords, removeLink, sessionLinks, startedFrom } from "./links";

const link = (number: number, patch: Partial<WorkLink> = {}): WorkLink => ({
  session_id: "s1",
  repo_id: "repo-api",
  kind: "issue",
  number,
  url: `https://github.com/acme/api/issues/${number}`,
  title: `Issue ${number}`,
  origin: "user",
  branch: null,
  linked_at: 1000 + number,
  ...patch,
});

describe("links", () => {
  it("adds a link once and removes only what the user or a branch linked", () => {
    const one = addLink([], link(3));
    expect(addLink(one, link(3, { title: "again" }))).toBe(one);
    const both = addLink(one, link(7, { origin: "opened", kind: "pull_request" }));
    expect(removeLink(both, { repo_id: "repo-api", kind: "issue", number: 3 })).toEqual([both[1]]);
    expect(removeLink(both, { repo_id: "repo-api", kind: "pull_request", number: 7 })).toEqual(
      both,
    );
  });

  it("links what the session opened as opened, keeping when it was first linked", () => {
    const repos = [makeSessionRepo("api", { branch: "calin/x" })];
    const byHand = [link(5, { kind: "pull_request", linked_at: 10 })];
    const opened = linkOpened(byHand, "s1", makePullRequest("api", 5), repos, 99);
    expect(opened).toEqual([
      {
        ...byHand[0],
        url: "https://github.com/acme/api/pull/5",
        title: "Add a health check",
        origin: "opened",
        branch: "calin/x",
        linked_at: 10,
      },
    ]);
    // A pull request of a repo the session never attached links nothing.
    expect(linkOpened([], "s1", makePullRequest("gone", 1), repos, 99)).toEqual([]);
  });

  it("puts the issue the session started from first, once", () => {
    const issue = { repo_id: "repo-api", number: 3, title: "Issue 3", url: "u" };
    const session = makeSession("s1", 500, { issue });
    expect(startedFrom(makeSession("s2"))).toBeUndefined();
    const folded = [link(3), link(4)];
    const links = sessionLinks(session, folded, [], true);
    expect(links.map((one) => [one.number, one.origin])).toEqual([
      [3, "started_from"],
      [4, "user"],
    ]);
    // Until the events are applied, what the server answered.
    expect(sessionLinks(session, folded, [link(9)], false)).toEqual([link(9)]);
    expect(linkWords(link(4, { kind: "pull_request" }))).toBe("Pull request #4: Issue 4");
  });
});
