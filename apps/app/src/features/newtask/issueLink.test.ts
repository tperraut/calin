import { describe, expect, it } from "vite-plus/test";
import {
  issueLinksIn,
  linkKey,
  MAX_LINKED_ISSUES,
  ownerRepoOfRemote,
  repoOfLink,
} from "./issueLink";

describe("issueLinksIn", () => {
  it("finds every issue link, in order of first appearance, among other text", () => {
    expect(
      issueLinksIn(
        "Fix it.\nhttps://github.com/acme/web/issues/85 and (https://github.com/a/b/issues/2), then https://github.com/acme/web/issues/9.",
      ).links,
    ).toEqual([
      { owner: "acme", repo: "web", number: 85 },
      { owner: "a", repo: "b", number: 2 },
      { owner: "acme", repo: "web", number: 9 },
    ]);
  });

  it("keeps two issues of one repo, and counts a repeated one once whatever its case", () => {
    const found = issueLinksIn(
      "https://github.com/acme/web/issues/1 https://github.com/Acme/Web/issues/2 https://github.com/ACME/WEB/issues/1 https://github.com/acme/web/issues/1#issuecomment-5",
    );
    expect(found.links.map((link) => link.number)).toEqual([1, 2]);
    // The first spelling stands.
    expect(found.links[1]).toEqual({ owner: "Acme", repo: "Web", number: 2 });
    expect(found.more).toBe(0);
  });

  it("finds nothing in a text without one, or with a pull request or a bare number", () => {
    for (const text of [
      "",
      "see web#85",
      "https://github.com/acme/web/pull/85",
      "https://example.com/acme/web/issues/85",
      "https://github.com/acme/web/issues/0",
    ]) {
      expect(issueLinksIn(text)).toEqual({ links: [], more: 0 });
    }
  });

  it("skips a pull request link between two issue links", () => {
    const found = issueLinksIn(
      "https://github.com/acme/web/issues/1 https://github.com/acme/web/pull/2 https://github.com/acme/web/issues/3",
    );
    expect(found.links.map((link) => link.number)).toEqual([1, 3]);
  });

  it("stops at the number: a comment anchor or a full stop is not part of it", () => {
    expect(
      issueLinksIn("https://github.com/acme/web/issues/85#issuecomment-1.").links[0]?.number,
    ).toBe(85);
  });

  it("keeps the first ones past the cap and counts the others", () => {
    const text = Array.from(
      { length: MAX_LINKED_ISSUES + 3 },
      (_, index) => `https://github.com/acme/web/issues/${index + 1}`,
    ).join(" ");
    const found = issueLinksIn(text);
    expect(found.links).toHaveLength(MAX_LINKED_ISSUES);
    expect(found.links[MAX_LINKED_ISSUES - 1]?.number).toBe(MAX_LINKED_ISSUES);
    expect(found.more).toBe(3);
  });

  it("keys a link by owner, repo and number without case", () => {
    expect(linkKey({ owner: "Acme", repo: "Web", number: 4 })).toBe("acme/web#4");
  });
});

describe("ownerRepoOfRemote and repoOfLink", () => {
  it.each([
    ["https://github.com/Acme/web.git", "acme/web"],
    ["git@github.com:acme/web.git", "acme/web"],
    ["https://github.com/acme/web", "acme/web"],
    ["https://gitlab.com/acme/web", undefined],
    [null, undefined],
  ])("reads %s as %s", (remote, expected) => {
    expect(ownerRepoOfRemote(remote)).toBe(expected);
  });

  it("matches a link to the repo whose remote or declared URL names it", () => {
    const repos = [
      { id: "1", remote_url: null, url: null },
      { id: "2", remote_url: "git@github.com:acme/web.git", url: null },
      { id: "3", remote_url: null, url: "https://github.com/acme/api.git" },
    ];
    expect(repoOfLink(repos, { owner: "ACME", repo: "web", number: 1 })?.id).toBe("2");
    expect(repoOfLink(repos, { owner: "acme", repo: "api", number: 1 })?.id).toBe("3");
    expect(repoOfLink(repos, { owner: "acme", repo: "infra", number: 1 })).toBeUndefined();
  });
});
