import type { Artifact } from "@calin/client/gen/Artifact";
import { describe, expect, it } from "vite-plus/test";
import type { Session } from "@calin/client/gen/Session";
import { makeSession } from "@calin/client/testing/fixtures";
import { artifactKey, artifactMeta, artifactName, artifactsVersion, isPicture } from "./model";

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

describe("when the artifacts are read again", () => {
  const session = (id: string, status: Session["status"], head_seq = 1, root = "t1"): Session =>
    makeSession(id, 1000, { status, head_seq, updated_at: head_seq, root_session_id: root });

  it("follows the sessions of the task and their status, never their events", () => {
    const before = artifactsVersion([session("t1", "running"), session("c1", "running")], "t1");
    // A running agent writes events all the time: no new read.
    expect(
      artifactsVersion([session("t1", "running", 50), session("c1", "running", 90)], "t1"),
    ).toBe(before);
    // A session ends, or a child starts: read again.
    expect(artifactsVersion([session("t1", "running"), session("c1", "review")], "t1")).not.toBe(
      before,
    );
    expect(
      artifactsVersion(
        [session("t1", "running"), session("c1", "running"), session("c2", "queued")],
        "t1",
      ),
    ).not.toBe(before);
  });

  it("ignores the sessions of other tasks", () => {
    const own = artifactsVersion([session("t1", "running")], "t1");
    expect(artifactsVersion([session("t1", "running"), session("o1", "done", 1, "t2")], "t1")).toBe(
      own,
    );
  });
});
