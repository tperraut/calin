import { createRoot, flush } from "solid-js";
import { afterEach, beforeEach, describe, expect, it, vi } from "vite-plus/test";
import type { WorkflowCheck } from "@calin/client/gen/WorkflowCheck";
import { blankDraft } from "../lib/workflowDraft";
import { CHECK_DELAY_MS, savedWords, savingWords, validId, WorkflowEditor } from "./workflowEditor";

const answer = (patch: Partial<WorkflowCheck> = {}): WorkflowCheck => ({
  yaml: "version: 1\n",
  draft: blankDraft("Read"),
  problems: [],
  has_comments: false,
  ...patch,
});

function setup(check: Partial<WorkflowCheck> = {}) {
  const app = {
    checkWorkflow: vi.fn(() => Promise.resolve(answer(check))),
    workflowSource: vi.fn((id: string) =>
      Promise.resolve({ id, path: `.calin/workflows/${id}.yaml`, yaml: "# note\nversion: 1\n" }),
    ),
    saveWorkflow: vi.fn(() =>
      Promise.resolve({
        id: "x",
        path: ".calin/workflows/x.yaml",
        created: false,
        commit: "abcdef123",
      }),
    ),
  };
  let dispose = () => {};
  const editor = createRoot((done) => {
    dispose = done;
    return new WorkflowEditor(app, "x");
  });
  return { app, editor, dispose };
}

/** Lets the engine's answers land. */
async function settle(): Promise<void> {
  await vi.advanceTimersByTimeAsync(CHECK_DELAY_MS + 1);
  flush();
}

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
});

describe("the workflow editor", () => {
  it("undoes and redoes the graph's edits, and typing YAML forgets them", async () => {
    const { editor } = setup();
    editor.applyDraft(blankDraft("One"));
    flush();
    editor.addKind("check");
    flush();
    expect(editor.draft()?.nodes.map((node) => node.id)).toContain("check");
    expect(editor.selected()).toBe("check");
    editor.undo();
    flush();
    expect(editor.draft()?.nodes.map((node) => node.id)).not.toContain("check");
    editor.redo();
    flush();
    expect(editor.draft()?.nodes.map((node) => node.id)).toContain("check");
    editor.redo();
    flush();
    editor.editYaml("version: 1\n");
    flush();
    expect(editor.history()).toEqual({ past: [], future: [] });
    await settle();
    expect(editor.draft()?.name).toBe("Read");
  });

  it("wires a new node to the way out the + picked", () => {
    const { editor } = setup();
    editor.applyDraft(blankDraft("One"));
    flush();
    editor.addAfter("work", "failed");
    flush();
    expect(editor.waiting).toEqual({ from: "work", port: "failed" });
    editor.addKind("end");
    flush();
    expect(editor.draft()?.edges).toContainEqual({ from: "work.failed", to: "end" });
    expect(editor.waiting).toBeUndefined();
    editor.connect("start", "next", "end");
    flush();
    expect(editor.draft()?.edges).toContainEqual({ from: "start", to: "end" });
  });

  it("never removes the start, and removes any other node with its edges", () => {
    const { editor } = setup();
    editor.applyDraft(blankDraft("One"));
    flush();
    editor.remove("start");
    editor.remove("nothing");
    flush();
    expect(editor.draft()?.nodes).toHaveLength(3);
    editor.remove("work");
    flush();
    expect(editor.draft()?.nodes.map((node) => node.id)).toEqual(["start", "done"]);
    expect(editor.draft()?.edges).toEqual([]);
  });

  it("holds a graph edit of a file with comments until the reader chooses", async () => {
    const { app, editor } = setup({ has_comments: true });
    editor.open("x", false);
    await settle();
    expect(app.workflowSource).toHaveBeenCalledWith("x");
    expect(editor.original()).toContain("# note");
    const before = editor.draft();
    editor.addKind("gate");
    flush();
    expect(editor.held()).toBeDefined();
    expect(editor.draft()).toBe(before);
    editor.keepComments();
    flush();
    expect([editor.held(), editor.tab()]).toEqual([undefined, "yaml"]);
    editor.addKind("gate");
    flush();
    editor.dropComments();
    flush();
    expect(editor.draft()?.nodes.map((node) => node.id)).toContain("gate");
    // Once said, the comments may go: the next edit is not held.
    editor.addKind("ask");
    flush();
    expect(editor.held()).toBeUndefined();
  });

  it("opens a copy as a new file named after the original", async () => {
    const { editor } = setup({ has_comments: true });
    editor.open("x", true);
    await settle();
    expect(editor.id()).toBe("x-copy");
    expect(editor.draft()?.name).toBe("Copy of x");
    expect(editor.history().past).toEqual([]);
  });

  it("shows the engine's problems on their node, those about its edges too", async () => {
    const { editor } = setup({
      problems: [
        { node_id: "work", edge_index: null, line: null, message: "empty prompt" },
        { node_id: null, edge_index: 1, line: null, message: "bad edge" },
        { node_id: null, edge_index: null, line: null, message: "general" },
      ],
    });
    editor.applyDraft(blankDraft("One"));
    await settle();
    expect(editor.problems("work")).toEqual(["empty prompt", "bad edge"]);
    expect(editor.problems("start")).toEqual([]);
    expect(editor.lines("work").first).toBe("default runner · default model");
    expect(editor.lines("missing").first).toBe("");
  });

  it("keeps only the newest answer, and says why the engine could not be asked", async () => {
    const { app, editor } = setup();
    app.checkWorkflow.mockImplementationOnce(() => Promise.reject(new Error("offline")));
    editor.editYaml("a: 1\n");
    await settle();
    expect(editor.problemList().map((problem) => problem.message)).toEqual(["offline"]);
  });

  it("saves, and says where and which commit", async () => {
    const { app, editor } = setup();
    editor.editYaml("version: 1\n");
    flush();
    await editor.save(true);
    flush();
    expect(app.saveWorkflow).toHaveBeenCalledWith("x", { yaml: "version: 1\n", commit: true });
    expect(savingWords(editor.saving())).toBe(
      "Saved to .calin/workflows/x.yaml and committed (abcdef1).",
    );
    editor.forgetSaved();
    flush();
    expect(editor.saving()).toEqual({ status: "idle" });
    app.saveWorkflow.mockImplementationOnce(() => Promise.reject(new Error("refused")));
    await editor.save(false);
    flush();
    expect(savingWords(editor.saving())).toBe("refused");
  });
});

describe("the editor's words", () => {
  it("names a saved file and its commit, and checks ids", () => {
    expect(savedWords("a.yaml", null)).toBe("Saved to a.yaml.");
    expect(savingWords({ status: "idle" })).toBeUndefined();
    expect(savingWords({ status: "saving" })).toBeUndefined();
    expect([validId("fix-1"), validId("quick"), validId("A")]).toEqual([true, false, false]);
  });
});
