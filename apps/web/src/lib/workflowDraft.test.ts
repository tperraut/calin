import { describe, expect, it } from "vite-plus/test";
import {
  addNode,
  blankDraft,
  cardLines,
  draftFrom,
  draftGraph,
  portsOf,
  removeNode,
  renameNode,
  setField,
  setTarget,
  targetOf,
} from "./workflowDraft";

describe("a workflow draft", () => {
  it("is read back only when it has nodes and edges to edit", () => {
    expect(draftFrom({ name: "x", nodes: [{ id: "a", type: "start" }], edges: [] })?.version).toBe(
      1,
    );
    expect(draftFrom("text")).toBeUndefined();
    expect(draftFrom({ nodes: [{ type: "start" }] })).toBeUndefined();
    expect(draftFrom({ nodes: [], edges: [{ from: 1 }] })).toBeUndefined();
  });

  it("has the ports of the spec's table, verdicts included", () => {
    const names = (node: Parameters<typeof portsOf>[0]) => portsOf(node).map((port) => port.name);
    expect(names({ id: "s", type: "start" })).toEqual(["next"]);
    expect(names({ id: "a", type: "agent" })).toEqual(["done", "failed"]);
    expect(names({ id: "r", type: "agent", verdicts: ["approve", "changes"] })).toEqual([
      "approve",
      "changes",
      "failed",
    ]);
    expect(
      portsOf({ id: "l", type: "loop" }).find((port) => port.name === "exhausted")?.failure,
    ).toBe(true);
    expect(names({ id: "e", type: "end" })).toEqual([]);
  });

  it("wires, rewires and unwires one port at a time", () => {
    let draft = blankDraft("Try");
    expect(targetOf(draft, "start", "next")).toBe("work");
    expect(targetOf(draft, "work", "done")).toBe("done");
    const added = addNode(draft, "check");
    draft = setTarget(added.draft, "work", "done", added.id);
    draft = setTarget(draft, "check", "pass", "done");
    expect(targetOf(draft, "work", "done")).toBe("check");
    expect(draft.edges).toContainEqual({ from: "check.pass", to: "done" });
    draft = setTarget(draft, "start", "next", "check");
    expect(draft.edges).toContainEqual({ from: "start", to: "check" });
    draft = setTarget(draft, "check", "pass", undefined);
    expect(targetOf(draft, "check", "pass")).toBeUndefined();
  });

  it("renames and removes a node with its edges, and edits fields", () => {
    let draft = renameNode(blankDraft("Try"), "work", "build");
    expect(draft.edges).toEqual([
      { from: "start", to: "build" },
      { from: "build.done", to: "done" },
    ]);
    draft = setField(draft, "build", "fresh", true);
    expect(draft.nodes[1].fresh).toBe(true);
    draft = setField(draft, "build", "fresh", undefined);
    expect("fresh" in draft.nodes[1]).toBe(false);
    draft = removeNode(draft, "build");
    expect(draft.edges).toEqual([]);
    expect(addNode(addNode(draft, "loop").draft, "loop").id).toBe("loop-2");
  });

  it("says on each card what matters about its node", () => {
    const card = (node: Record<string, unknown>) => cardLines({ id: "x", type: "", ...node });
    expect(card({ type: "agent", prompt: "Do it\nnow", runner: "claude", model: "opus" })).toEqual({
      first: "claude · opus",
      mono: true,
      second: "Do it",
    });
    expect(card({ type: "agent" }).first).toBe("default runner · default model");
    expect(card({ type: "check", command: "make test", repo: "api" })).toEqual({
      first: "make test",
      mono: true,
      second: "in api",
    });
    expect(card({ type: "check" })).toEqual({
      first: "The repos' own checks",
      mono: false,
      second: "",
    });
    expect(card({ type: "loop", max: 3 }).first).toBe("At most 3 times");
    expect(card({ type: "loop" }).first).toBe("At most ? times");
    expect(card({ type: "ask", question: "Which?", options: ["a", "b"] }).second).toBe("a, b");
    expect(card({ type: "parallel", branches: [{ id: "a" }, { id: "b" }] })).toEqual({
      first: "2 branches",
      mono: false,
      second: "a, b",
    });
    expect(card({ type: "ship", draft: false })).toEqual({
      first: "Title from the session",
      mono: false,
      second: "Ready pull requests",
    });
    expect(card({ type: "ship", title: "Fix" }).second).toBe("Draft pull requests");
    expect(card({ type: "end", status: "failed" }).first).toBe("Failed");
    expect(card({ type: "gate", message: "Go?" }).first).toBe("Go?");
    // A kind named like an object's own property is still only a kind.
    expect(card({ type: "toString" }).first).toBe("");
  });

  it("draws as the run's view does, leaving out edges to nothing", () => {
    const draft = blankDraft("Try");
    draft.edges.push({ from: "work.failed", to: "nowhere" });
    const graph = draftGraph(draft);
    expect(graph.nodes.map((node) => node.kind)).toEqual(["start", "agent", "end"]);
    expect(graph.edges).toEqual([
      { from: "start", port: "next", to: "work" },
      { from: "work", port: "done", to: "done" },
    ]);
    expect(graph.nodes[1].label).toBe("{{task}}");
  });
});
