import { makeSession } from "@calin/client/testing/fixtures";
import { describe, expect, it } from "vite-plus/test";
import { pullSummary, repoNames } from "./model";

const name = (repoId: string) => `name of ${repoId}`;

describe("pullSummary", () => {
  it("says there is none", () => {
    expect(pullSummary(makeSession("s1"), name)).toBe("No pull request");
  });

  it("names the first pull request and counts the rest", () => {
    const session = makeSession("s1", 1, {
      linked_pull_requests: [
        { repo_id: "api", kind: "pull_request", number: 409 },
        { repo_id: "web", kind: "pull_request", number: 7 },
      ],
    });
    expect(pullSummary(session, name)).toBe("name of api #409 · linked · +1 more");
  });

  it("names a pull request's repo as the task attached it", () => {
    const session = makeSession("s1", 1, {
      attached_repos: [
        { id: "1", repo_id: "api", name: "billing-api", mode: "write", primary: true },
      ],
      linked_pull_requests: [{ repo_id: "api", kind: "pull_request", number: 4 }],
    });
    expect(pullSummary(session, name)).toBe("billing-api #4 · linked");
  });
});

describe("repoNames", () => {
  it("lists the attached repos in order", () => {
    const session = makeSession("s1", 1, {
      attached_repos: [
        { id: "1", repo_id: "a", name: "api", mode: "write", primary: true },
        { id: "2", repo_id: "w", name: "web", mode: "write", primary: false },
      ],
    });
    expect(repoNames(session)).toBe("api, web");
  });
});
