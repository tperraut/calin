import { describe, expect, it } from "vite-plus/test";
import { issueLinkIn, ownerRepoOfRemote, repoOfLink } from "./issueLink";

describe("issueLinkIn", () => {
  it("finds the first issue link in a text", () => {
    expect(
      issueLinkIn(
        "Fix it.\nhttps://github.com/acme/web/issues/85 and https://github.com/a/b/issues/2",
      ),
    ).toEqual({ owner: "acme", repo: "web", number: 85 });
  });

  it("finds nothing in a text without one, or with a pull request or a bare number", () => {
    expect(issueLinkIn("")).toBeUndefined();
    expect(issueLinkIn("see web#85")).toBeUndefined();
    expect(issueLinkIn("https://github.com/acme/web/pull/85")).toBeUndefined();
    expect(issueLinkIn("https://example.com/acme/web/issues/85")).toBeUndefined();
    expect(issueLinkIn("https://github.com/acme/web/issues/0")).toBeUndefined();
  });

  it("stops at the number: a comment anchor or a full stop is not part of it", () => {
    expect(issueLinkIn("https://github.com/acme/web/issues/85#issuecomment-1.")?.number).toBe(85);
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
