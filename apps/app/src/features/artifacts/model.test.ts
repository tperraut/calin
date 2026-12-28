import type { Artifact } from "@calin/client/gen/Artifact";
import { describe, expect, it } from "vite-plus/test";
import type { Session } from "@calin/client/gen/Session";
import { makeSession, makeSessionRepo } from "@calin/client/testing/fixtures";
import {
  artifactCards,
  artifactKey,
  artifactMeta,
  artifactName,
  artifactsVersion,
  isPicture,
} from "./model";

const graph: Artifact = {
  session_id: "s1",
  session_title: "Fix the login",
  session_repo_id: "r1",
  repo: "api",
  path: ".archify/architecture-x-1/x.html",
  kind: "html",
  size: 10,
  modified: 1,
  for_user: true,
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

describe("Value order", () => {
  const other = { ...graph, repo: "web", path: "other/x.html" };
  const plan = { ...graph, path: "docs/plan.md", kind: "markdown" } satisfies Artifact;
  const all = [other, plan, graph];

  it("recognizes complete paths in links and keeps newest within each group", () => {
    expect(
      artifactCards(all, "", "value", "See [graph](api/" + graph.path + ") and plan.md."),
    ).toEqual([plan, graph, other]);
    expect(artifactCards(all, "", "value", "Read my-plan.md or plan.md.bak.")).toEqual(all);
    expect(all).toEqual([other, plan, graph]);
  });

  it("resolves a duplicate filename against the whole list before filtering", () => {
    expect(artifactCards(all, "api", "value", "x.html")).toEqual([plan, graph]);
    expect(artifactCards(all, "", "value", graph.path)).toEqual([graph, other, plan]);
    expect(artifactCards(all, "", "newest", graph.path)).toEqual(all);
  });

  it("prefers an exact path at the root over another file's basename", () => {
    const root = { ...plan, path: "plan.md" };
    expect(artifactCards([other, plan, root], "", "value", "plan.md")).toEqual([root, other, plan]);
  });

  it("uses a Markdown link's destination even when the label names another file", () => {
    expect(artifactCards(all, "", "value", "[plan.md](other/old.md)")).toEqual(all);
    expect(artifactCards(all, "", "value", "[plan.md](<api/docs/plan.md>)")).toEqual([
      plan,
      other,
      graph,
    ]);
  });

  it("decodes link destinations without changing literal plus signs or invalid escapes", () => {
    const report = { ...plan, path: "docs/été+100%.md" };
    for (const text of ["[report](docs/%C3%A9t%C3%A9+100%25.md)", "`docs/été+100%.md`"]) {
      expect(artifactCards([other, report], "", "value", text)).toEqual([report, other]);
    }
  });

  it("uses the absolute worktree or work folder to distinguish identical paths", () => {
    const child = { ...plan, session_id: "child" };
    expect(artifactCards([other, plan, child], "", "value", "api/docs/plan.md")).toEqual([
      other,
      plan,
      child,
    ]);
    const repos = (id: string) => [makeSessionRepo("r1", { path: `/code/.worktrees/${id}` })];
    expect(
      artifactCards([plan, child], "", "value", "/code/.worktrees/child/docs/plan.md", repos),
    ).toEqual([child, plan]);
    const work = { ...child, session_repo_id: null, repo: null };
    expect(
      artifactCards([plan, work], "", "value", "/home/me/.calin/sessions/child/work/docs/plan.md"),
    ).toEqual([work, plan]);
    expect(artifactCards(all, "", "value", "/unrelated/plan.md")).toEqual(all);
  });

  it("recognizes a work folder under the user's home", () => {
    const work = { ...plan, session_repo_id: null, repo: null };
    expect(
      artifactCards([other, work], "", "value", "~/.calin/sessions/s1/work/docs/plan.md"),
    ).toEqual([work, other]);
  });

  it("recognizes a file of the artifacts folder by its absolute path", () => {
    const mine = { ...plan, session_repo_id: null, repo: null, path: "artifacts/report.md" };
    const childs = { ...mine, session_id: "child" };
    const path = "/home/me/.calin/sessions/child/work/artifacts/report.md";
    for (const text of [path, `See \`${path}\`.`, `[the report](${path})`]) {
      expect(artifactCards([mine, childs], "", "value", text)).toEqual([childs, mine]);
    }
  });

  it("recognizes a home-relative worktree and keeps similar paths separate", () => {
    const child = { ...plan, session_id: "child" };
    const repos = (id: string) => [makeSessionRepo("r1", { path: `/home/me/code/${id}` })];
    expect(artifactCards([plan, child], "", "value", "~/code/child/docs/plan.md", repos)).toEqual([
      child,
      plan,
    ]);
    expect(artifactCards([other, plan], "", "value", "~/wrong/docs/plan.md", repos)).toEqual([
      other,
      plan,
    ]);
  });

  it("keeps paths visible between angle brackets outside Markdown link destinations", () => {
    for (const text of [
      "Load < 2 s, see `docs/plan.md` -> ok",
      '<a href="docs/plan.md">Plan</a>',
    ]) {
      expect(artifactCards(all, "", "value", text)).toEqual([plan, other, graph]);
    }
  });

  it("understands line references in code spans", () => {
    for (const ref of [
      "`docs/plan.md:12`",
      "`plan.md:12:8`",
      "`docs/plan.md#L12`",
      "`docs/plan.md:12-20`",
      "`docs/plan.md#L12-L20`",
    ]) {
      expect(artifactCards(all, "", "value", ref)).toEqual([plan, other, graph]);
    }
  });

  it("recognizes paths with spaces in code spans and encoded links", () => {
    const report = { ...plan, path: "reports/test results.md" };
    for (const text of [
      "See `reports/test results.md`",
      "[Results](./reports/test%20results.md)",
      "[Results](<reports/test results.md>)",
    ]) {
      expect(artifactCards([other, report], "", "value", text)).toEqual([report, other]);
    }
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
