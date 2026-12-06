import type { Artifact } from "@calin/client/gen/Artifact";
import { describe, expect, it } from "vite-plus/test";
import { artifactKey, artifactMeta, artifactName, isPicture } from "./model";

const graph: Artifact = {
  session_id: "s1",
  session_title: "Fix the login",
  session_repo_id: "r1",
  repo: "api",
  path: ".archify/architecture-x-1/x.html",
  kind: "html",
  size: 10,
  modified: 1,
};

describe("an artifact's words", () => {
  it("names the file, then says what, where and by whom", () => {
    expect(artifactName(graph)).toBe("x.html");
    expect(artifactMeta(graph)).toBe(
      "Page · api/.archify/architecture-x-1/x.html · by Fix the login",
    );
  });

  it("leaves out the repo for a session's work folder", () => {
    const folder = {
      ...graph,
      repo: null,
      session_repo_id: null,
      path: "plan.md",
      kind: "markdown" as const,
    };
    expect(artifactMeta(folder)).toBe("Document · plan.md · by Fix the login");
    expect(artifactKey(folder)).toBe("s1||plan.md");
  });

  it("tells one artifact from another by session, repo and path", () => {
    expect(artifactKey(graph)).toBe("s1|r1|.archify/architecture-x-1/x.html");
    expect(artifactKey({ ...graph, session_id: "s2" })).not.toBe(artifactKey(graph));
  });

  it("draws diagrams and images as pictures and nothing else", () => {
    expect(["markdown", "html", "svg", "image"].map((kind) => isPicture(kind as never))).toEqual([
      false,
      false,
      true,
      true,
    ]);
  });
});
