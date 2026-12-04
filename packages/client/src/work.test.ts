import { describe, expect, it } from "vite-plus/test";
import { preselectedMethod } from "./work";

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
