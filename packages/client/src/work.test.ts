import { describe, expect, it } from "vite-plus/test";
import { COPILOT_REVIEWER, isCopilot, preselectedMethod } from "./work";

describe("the merge dialog's method", () => {
  it("is a merge commit by default, and when the repo's methods are unknown", () => {
    expect(preselectedMethod(["merge", "squash", "rebase"])).toEqual({ method: "merge" });
    expect(preselectedMethod([])).toEqual({ method: "merge" });
    expect(preselectedMethod(undefined)).toEqual({ method: "merge" });
  });

  it("is the first allowed one, with why, when the repo allows no merge commit", () => {
    const why = "This repo does not allow merge commits.";
    expect(preselectedMethod(["rebase", "squash"])).toEqual({ method: "squash", why });
    expect(preselectedMethod(["rebase"])).toEqual({ method: "rebase", why });
  });
});

describe("Copilot as a reviewer", () => {
  it("is known by the names GitHub gives it, in any case", () => {
    for (const login of [
      "copilot-pull-request-reviewer",
      "Copilot",
      "COPILOT",
      "@copilot",
      "copilot-pull-request-reviewer[bot]",
      " Copilot ",
    ]) {
      expect(isCopilot(login), login).toBe(true);
    }
    expect(isCopilot(COPILOT_REVIEWER)).toBe(true);
  });

  it("is not a person, a team or nobody", () => {
    for (const login of ["octocat", "acme/copilot", "copilot-swe-agent", "", null, undefined]) {
      expect(isCopilot(login), String(login)).toBe(false);
    }
  });
});
