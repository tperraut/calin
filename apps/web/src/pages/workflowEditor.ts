import { createMemo, createSignal, type Accessor, type Setter } from "solid-js";
import type { WorkflowCheck } from "@calin/client/gen/WorkflowCheck";
import type { WorkflowProblem } from "@calin/client/gen/WorkflowProblem";
import type { WorkflowRun } from "@calin/client/gen/WorkflowRun";
import { errorMessage } from "../lib/errors";
import { noUndo, recorded, redone, undone, type Undo } from "../lib/undo";
import { startRun } from "../lib/workflow";
import {
  addNode,
  cardLines,
  draftFrom,
  draftGraph,
  edgeSource,
  removeNode,
  setTarget,
  type CardLines,
  type NodeKind,
  type WorkflowDraft,
} from "../lib/workflowDraft";
import type { WorkflowEditing } from "../panels/graph/workflowEditing";
import type { AppState } from "../state/app";

// What the workflow editor holds and does (workspace spec, section 4), apart
// from how it is drawn.

/** How long typing rests before the engine is asked. */
export const CHECK_DELAY_MS = 300;

const ID_PATTERN = /^[a-z0-9][a-z0-9_-]{0,63}$/;
export const validId = (id: string): boolean => ID_PATTERN.test(id) && id !== "quick";

export type Saving =
  | { status: "idle" }
  | { status: "saving" }
  | { status: "saved"; words: string }
  | { status: "error"; message: string };

export type Waiting = { from: string; port: string };

type EditorApp = Pick<AppState, "checkWorkflow" | "workflowSource" | "saveWorkflow">;

const NO_LINES: CardLines = { first: "", mono: false, second: "" };

/** True when `problem` is about node `id`, or about an edge that leaves it. */
function isAbout(problem: WorkflowProblem, id: string, draft: WorkflowDraft | undefined): boolean {
  if (problem.node_id !== null) return problem.node_id === id;
  const edge = problem.edge_index === null ? undefined : draft?.edges[problem.edge_index];
  return edge !== undefined && draft !== undefined && edgeSource(edge, draft.nodes).node === id;
}

/** "Saved to …" with the commit's short id when there is one. */
export function savedWords(path: string, commit: string | null): string {
  const committed = commit === null ? "" : ` and committed (${commit.slice(0, 7)})`;
  return `Saved to ${path}${committed}.`;
}

/** What the save bar says, when it says anything. */
export function savingWords(saving: Saving): string | undefined {
  if (saving.status === "saved") return saving.words;
  return saving.status === "error" ? saving.message : undefined;
}

// A class rather than a closure of functions: each method then stands, and is measured, on its own.
export class WorkflowEditor implements WorkflowEditing {
  readonly id: Accessor<string>;
  readonly setId: Setter<string>;
  readonly draft: Accessor<WorkflowDraft | undefined>;
  readonly yaml: Accessor<string>;
  readonly original: Accessor<string>;
  readonly problemList: Accessor<readonly WorkflowProblem[]>;
  readonly loadError: Accessor<string | undefined>;
  readonly tab: Accessor<"graph" | "yaml">;
  readonly setTab: Setter<"graph" | "yaml">;
  readonly selected: Accessor<string | undefined>;
  readonly setSelected: Setter<string | undefined>;
  readonly reviewing: Accessor<boolean>;
  readonly setReviewing: Setter<boolean>;
  readonly saving: Accessor<Saving>;
  readonly history: Accessor<Undo<WorkflowDraft>>;
  /** The way out a node from the palette will be wired to (the "+" on the drawing). */
  readonly waitingFor: Accessor<Waiting | undefined>;
  readonly setWaiting: Setter<Waiting | undefined>;
  /** A graph edit held until the reader says the file's comments may go. */
  readonly held: Accessor<WorkflowDraft | undefined>;
  /** The draft as the run's view draws it. */
  readonly run: Accessor<WorkflowRun | undefined>;
  private readonly setDraft: Setter<WorkflowDraft | undefined>;
  private readonly setYaml: Setter<string>;
  private readonly setOriginal: Setter<string>;
  private readonly setProblems: Setter<readonly WorkflowProblem[]>;
  private readonly setLoadError: Setter<string | undefined>;
  private readonly setSaving: Setter<Saving>;
  private readonly setHistory: Setter<Undo<WorkflowDraft>>;
  private readonly setHeld: Setter<WorkflowDraft | undefined>;
  /** True while the YAML holds comments that a graph edit would drop. */
  private readonly hasComments: Accessor<boolean>;
  private readonly setHasComments: Setter<boolean>;
  private readonly app: EditorApp;
  private commentsMayGo = false;
  private asked = 0;
  private timer: ReturnType<typeof setTimeout> | undefined;
  /** Where the palette is, so the "+" can hand it the focus. */
  palette: HTMLElement | undefined;

  constructor(app: EditorApp, id: string) {
    this.app = app;
    [this.id, this.setId] = createSignal(id);
    [this.draft, this.setDraft] = createSignal<WorkflowDraft>();
    [this.yaml, this.setYaml] = createSignal("");
    [this.original, this.setOriginal] = createSignal("");
    [this.problemList, this.setProblems] = createSignal<readonly WorkflowProblem[]>([]);
    [this.loadError, this.setLoadError] = createSignal<string>();
    [this.tab, this.setTab] = createSignal<"graph" | "yaml">("graph");
    [this.selected, this.setSelected] = createSignal<string>();
    [this.reviewing, this.setReviewing] = createSignal(false);
    [this.saving, this.setSaving] = createSignal<Saving>({ status: "idle" });
    [this.history, this.setHistory] = createSignal<Undo<WorkflowDraft>>(noUndo());
    [this.waitingFor, this.setWaiting] = createSignal<Waiting>();
    [this.held, this.setHeld] = createSignal<WorkflowDraft>();
    [this.hasComments, this.setHasComments] = createSignal(false);
    this.run = createMemo(() => this.runOf(this.draft()));
  }

  private runOf(draft: WorkflowDraft | undefined): WorkflowRun | undefined {
    if (!draft) return undefined;
    return startRun({
      type: "workflow_started",
      workflow_id: this.id() || "new",
      name: draft.name,
      graph: draftGraph(draft),
      budget_usd: draft.budget_usd ?? null,
    });
  }

  /** Asks the engine, the newest question winning; `from` says which form is the reader's. */
  ask(from: "draft" | "yaml"): void {
    clearTimeout(this.timer);
    // Any answer still on its way is about an older text from now on.
    this.asked += 1;
    const mine = this.asked;
    this.timer = setTimeout(() => {
      const request = from === "draft" ? { draft: this.draft() } : { yaml: this.yaml() };
      this.app.checkWorkflow(request).then(
        (answer) => this.answered(mine, from, answer),
        (reason: unknown) => this.failed(mine, reason),
      );
    }, CHECK_DELAY_MS);
  }

  private answered(mine: number, from: "draft" | "yaml", answer: WorkflowCheck): void {
    if (mine !== this.asked) return;
    this.setProblems(answer.problems);
    this.setHasComments(answer.has_comments);
    if (from === "draft") {
      this.setYaml(answer.yaml);
      return;
    }
    const read = draftFrom(answer.draft);
    if (read) this.setDraft(read);
  }

  private failed(mine: number, reason: unknown): void {
    if (mine !== this.asked) return;
    this.setProblems([
      { node_id: null, edge_index: null, line: null, message: errorMessage(reason) },
    ]);
  }

  /** Takes a draft from the graph or the form; it can be undone. */
  applyDraft(next: WorkflowDraft): void {
    const before = this.draft();
    if (before) this.setHistory((now) => recorded(now, before));
    this.setDraft(next);
    this.ask("draft");
  }

  /** A change from the graph or the form: held first when it would drop the file's comments. */
  editDraft(next: WorkflowDraft): void {
    if (this.hasComments() && !this.commentsMayGo) this.setHeld(next);
    else this.applyDraft(next);
  }

  /** The reader lets the comments go: the held edit is made. */
  dropComments(): void {
    const next = this.held();
    this.commentsMayGo = true;
    this.setHeld(undefined);
    if (next) this.applyDraft(next);
  }

  /** The reader keeps the comments: the held edit is dropped, and the YAML is where to edit. */
  keepComments(): void {
    this.setHeld(undefined);
    this.setWaiting(undefined);
    this.setTab("yaml");
  }

  // The YAML box has its own undo; the graph's steps are about drafts that are no longer the text.
  editYaml(next: string): void {
    this.setYaml(next);
    this.setHistory(noUndo<WorkflowDraft>());
    this.ask("yaml");
  }

  /** One step back (`undone`) or forward (`redone`) through the graph's edits. */
  step(how: typeof undone): void {
    const now = this.draft();
    const moved = now && how(this.history(), now);
    if (!moved) return;
    this.setHistory(moved.undo);
    this.setDraft(moved.value);
    this.setWaiting(undefined);
    this.ask("draft");
  }

  undo(): void {
    this.step(undone);
  }

  redo(): void {
    this.step(redone);
  }

  /** Adds a node of `kind`, wired to the way out the "+" picked, if one was. */
  addKind(kind: NodeKind): void {
    const current = this.draft();
    if (!current) return;
    const added = addNode(current, kind);
    const after = this.waitingFor();
    this.editDraft(after ? setTarget(added.draft, after.from, after.port, added.id) : added.draft);
    this.setWaiting(undefined);
    this.setSelected(added.id);
  }

  /** Removes a node and its edges; never `start`, where a workflow begins. */
  remove(id: string): void {
    const current = this.draft();
    const node = current?.nodes.find((one) => one.id === id);
    if (!current || node === undefined || node.type === "start") return;
    this.editDraft(removeNode(current, id));
    this.setSelected(undefined);
  }

  // `WorkflowEditing`: what the drawing asks of the editor.

  lines(id: string): CardLines {
    const node = this.draft()?.nodes.find((one) => one.id === id);
    return node ? cardLines(node) : NO_LINES;
  }

  /** The engine's problems about a node, those about the edges that leave it with them. */
  problems(id: string): string[] {
    const draft = this.draft();
    return this.problemList()
      .filter((problem) => isAbout(problem, id, draft))
      .map((problem) => problem.message);
  }

  connect(from: string, port: string, to: string): void {
    const current = this.draft();
    if (current) this.editDraft(setTarget(current, from, port, to));
  }

  addAfter(from: string, port: string): void {
    this.setWaiting({ from, port });
    this.palette?.querySelector("button")?.focus();
  }

  get waiting(): Waiting | undefined {
    return this.waitingFor();
  }

  // Loading and saving.

  /** A file read: its text as the reader's; with `name`, a copy, which is a new file. */
  start(text: string, name?: string): void {
    this.app.checkWorkflow({ yaml: text }).then(
      (answer) => this.started(text, answer, name),
      (reason: unknown) => this.setLoadError(errorMessage(reason)),
    );
  }

  private started(text: string, answer: WorkflowCheck, name: string | undefined): void {
    const read = draftFrom(answer.draft);
    if (read && name !== undefined) {
      // Written from the graph, a copy's comments go with nothing to warn of.
      this.applyDraft({ ...read, name });
      this.setHistory(noUndo<WorkflowDraft>());
      return;
    }
    this.setYaml(text);
    this.setProblems(answer.problems);
    this.setHasComments(answer.has_comments);
    if (read) this.setDraft(read);
  }

  /** Opens workflow `id` of the home repo, or a copy of it with `copy`. */
  open(id: string, copy: boolean): void {
    this.app.workflowSource(id).then(
      (source) => {
        if (copy) {
          this.setId(`${id}-copy`);
          this.start(source.yaml, `Copy of ${id}`);
        } else {
          this.setOriginal(source.yaml);
          this.start(source.yaml);
        }
      },
      (reason: unknown) => this.setLoadError(errorMessage(reason)),
    );
  }

  /** A saved message goes once the text changes again. */
  forgetSaved(): void {
    this.setSaving((current) => (current.status === "saved" ? { status: "idle" } : current));
  }

  async save(commit: boolean): Promise<void> {
    this.setSaving({ status: "saving" });
    try {
      const saved = await this.app.saveWorkflow(this.id(), { yaml: this.yaml(), commit });
      this.setOriginal(this.yaml());
      this.setReviewing(false);
      this.setSaving({ status: "saved", words: savedWords(saved.path, saved.commit) });
    } catch (reason) {
      this.setSaving({ status: "error", message: errorMessage(reason) });
    }
  }

  dispose(): void {
    clearTimeout(this.timer);
  }
}
