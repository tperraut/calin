import { useParams, useSearchParams } from "@solidjs/router";
import { createEffect, createUniqueId, For, onSettled, Show, useContext } from "solid-js";
import type { JSX } from "@solidjs/web";
import { Icon } from "../components/Icon";
import type { WorkflowProblem } from "@calin/client/gen/WorkflowProblem";
import { createMediaQuery, WIDE_QUERY } from "../lib/media";
import { kindIconName, kindWord, NODE_KINDS } from "../lib/workflow";
import {
  blankDraft,
  portsOf,
  renameNode,
  setField,
  setTarget,
  targetOf,
  type DraftNode,
  type NodeKind,
  type WorkflowDraft,
} from "../lib/workflowDraft";
import { DiffView } from "../panels/editor/DiffView";
import { WorkflowView } from "../panels/graph/WorkflowView";
// The run view's own look: nodes, edges and the canvas controls.
import "../panels/graph/graph.css";
import { AppContext } from "../state/app";
import { onCommand, titleWithKey } from "../state/shortcuts";
import { savingWords, validId, WorkflowEditor, type Waiting } from "./workflowEditor";

// The workflow editor: workspace spec, section 4.

const label = "flex flex-col gap-1 text-sm";
const field = "field min-h-11 px-3";

function TextField(props: {
  name: string;
  value: unknown;
  multiline?: boolean;
  mono?: boolean;
  onChange: (value: string) => void;
}) {
  const text = () => (typeof props.value === "string" ? props.value : "");
  return (
    <label class={label}>
      <span class="font-medium">{props.name}</span>
      <Show
        when={props.multiline}
        fallback={
          <input
            class={[field, props.mono && "font-mono"]}
            value={text()}
            onChange={(event) => props.onChange(event.currentTarget.value)}
          />
        }
      >
        <textarea
          class={["field min-h-22 px-3 py-2", props.mono && "font-mono"]}
          rows="4"
          value={text()}
          onChange={(event) => props.onChange(event.currentTarget.value)}
        />
      </Show>
    </label>
  );
}

function Check(props: { name: string; value: unknown; onChange: (on: boolean) => void }) {
  return (
    <label class="flex min-h-11 items-center gap-2 text-sm">
      <input
        type="checkbox"
        class="size-4"
        checked={props.value === true}
        onChange={(event) => props.onChange(event.currentTarget.checked)}
      />
      {props.name}
    </label>
  );
}

const listText = (value: unknown): string =>
  Array.isArray(value) ? value.filter((item) => typeof item === "string").join(", ") : "";
const listOf = (text: string): string[] | undefined => {
  const items = text
    .split(",")
    .map((item) => item.trim())
    .filter((item) => item !== "");
  return items.length === 0 ? undefined : items;
};
const numberOf = (text: string): number | undefined =>
  text.trim() === "" || Number.isNaN(Number(text)) ? undefined : Number(text);

/** The fields of a node's type (workflows spec, section 3). */
function KindFields(props: { node: DraftNode; set: (field: string, value: unknown) => void }) {
  const n = () => props.node;
  const fields: Record<string, () => JSX.Element> = {
    agent: () => (
      <>
        <TextField
          name="Prompt"
          multiline
          value={n().prompt}
          onChange={(v) => props.set("prompt", v)}
        />
        <Check
          name="Fresh: a new child session"
          value={n().fresh}
          onChange={(on) => props.set("fresh", on || undefined)}
        />
        <TextField
          name="Verdicts, comma-separated"
          value={listText(n().verdicts)}
          onChange={(v) => props.set("verdicts", listOf(v))}
        />
        <TextField name="Runner" mono value={n().runner} onChange={(v) => props.set("runner", v)} />
        <TextField name="Model" mono value={n().model} onChange={(v) => props.set("model", v)} />
      </>
    ),
    check: () => (
      <>
        <TextField
          name="Command (empty: the repos' own checks)"
          mono
          value={n().command}
          onChange={(v) => props.set("command", v)}
        />
        <TextField name="Repo" mono value={n().repo} onChange={(v) => props.set("repo", v)} />
        <TextField
          name="Timeout in seconds"
          value={n().timeout_seconds === undefined ? "" : String(n().timeout_seconds)}
          onChange={(v) => props.set("timeout_seconds", numberOf(v))}
        />
      </>
    ),
    loop: () => (
      <TextField
        name="At most (1 to 20)"
        value={n().max === undefined ? "" : String(n().max)}
        onChange={(v) => props.set("max", numberOf(v))}
      />
    ),
    gate: () => (
      <TextField name="Message" value={n().message} onChange={(v) => props.set("message", v)} />
    ),
    ask: () => (
      <>
        <TextField
          name="Question"
          value={n().question}
          onChange={(v) => props.set("question", v)}
        />
        <TextField
          name="Options, comma-separated"
          value={listText(n().options)}
          onChange={(v) => props.set("options", listOf(v))}
        />
      </>
    ),
    parallel: () => <BranchesField node={n()} set={props.set} />,
    commit: () => (
      <TextField name="Message" value={n().message} onChange={(v) => props.set("message", v)} />
    ),
    ship: () => (
      <>
        <TextField name="Title" value={n().title} onChange={(v) => props.set("title", v)} />
        <Check
          name="Draft pull requests"
          value={n().draft !== false}
          onChange={(on) => props.set("draft", on ? undefined : false)}
        />
      </>
    ),
    end: () => (
      <label class={label}>
        <span class="font-medium">Status</span>
        <select
          class={field}
          value={n().status === "failed" ? "failed" : "success"}
          onChange={(event) =>
            props.set("status", event.currentTarget.value === "failed" ? "failed" : undefined)
          }
        >
          <option value="success">Success</option>
          <option value="failed">Failed</option>
        </select>
      </label>
    ),
  };
  return <>{fields[n().type]?.()}</>;
}

type Branch = { id: string; prompt: string };

function BranchesField(props: { node: DraftNode; set: (field: string, value: unknown) => void }) {
  const branches = (): Branch[] =>
    Array.isArray(props.node.branches) ? (props.node.branches as Branch[]) : [];
  const change = (index: number, patch: Partial<Branch>) =>
    props.set(
      "branches",
      branches().map((branch, at) => (at === index ? { ...branch, ...patch } : branch)),
    );
  return (
    <fieldset class="flex flex-col gap-2">
      <legend class="text-sm font-medium">Branches (2 to 4)</legend>
      <For each={branches()}>
        {(branch, index) => (
          <div class="flex flex-col gap-1 rounded-md border border-line p-2">
            <TextField
              name="Id"
              mono
              value={branch.id}
              onChange={(v) => change(index(), { id: v })}
            />
            <TextField
              name="Prompt"
              multiline
              value={branch.prompt}
              onChange={(v) => change(index(), { prompt: v })}
            />
            <button
              type="button"
              class="btn self-start"
              onClick={() =>
                props.set(
                  "branches",
                  branches().filter((_, at) => at !== index()),
                )
              }
            >
              Remove branch
            </button>
          </div>
        )}
      </For>
      <button
        type="button"
        class="btn self-start"
        disabled={branches().length >= 4}
        onClick={() =>
          props.set("branches", [
            ...branches(),
            { id: `b${branches().length + 1}`, prompt: "{{task}}" },
          ])
        }
      >
        Add branch
      </button>
    </fieldset>
  );
}

/** One node: its id, its fields, where each port leads, and Delete. */
function NodeForm(props: {
  draft: WorkflowDraft;
  node: DraftNode;
  problems: readonly WorkflowProblem[];
  onDraft: (draft: WorkflowDraft) => void;
  onSelect: (id: string | undefined) => void;
  onRemove: (id: string) => void;
}) {
  const set = (fieldName: string, value: unknown) =>
    props.onDraft(setField(props.draft, props.node.id, fieldName, value));
  const others = () => props.draft.nodes.filter((node) => node.id !== props.node.id);
  return (
    <section aria-label={`Node ${props.node.id}`} class="flex flex-col gap-3" data-part="node-form">
      <div class="flex items-center justify-between gap-2">
        <h2 class="flex items-center gap-2 font-medium">
          <Icon name={kindIconName(props.node.type)} />
          {kindWord(props.node.type)}
        </h2>
        <Show when={props.node.type !== "start"}>
          <button
            type="button"
            class="btn gap-1.5 text-tone-danger"
            title="Delete node (Delete)"
            onClick={() => props.onRemove(props.node.id)}
          >
            <Icon name="trash" />
            Delete node
          </button>
        </Show>
      </div>
      <TextField
        name="Id"
        mono
        value={props.node.id}
        onChange={(id) => {
          const next = id.trim();
          if (next === "" || props.draft.nodes.some((node) => node.id === next)) return;
          props.onDraft(renameNode(props.draft, props.node.id, next));
          props.onSelect(next);
        }}
      />
      <KindFields node={props.node} set={set} />
      <Show when={portsOf(props.node).length > 0}>
        <fieldset class="flex flex-col gap-2">
          <legend class="text-sm font-medium">Where each way out leads</legend>
          <For each={portsOf(props.node)}>
            {(port) => (
              <label class="flex flex-wrap items-center gap-2 text-sm">
                <span class={["w-24 font-mono", port.failure && "text-tone-danger"]}>
                  {port.name}
                </span>
                <select
                  class={[field, "min-w-0 flex-1"]}
                  value={targetOf(props.draft, props.node.id, port.name) ?? ""}
                  onChange={(event) =>
                    props.onDraft(
                      setTarget(
                        props.draft,
                        props.node.id,
                        port.name,
                        event.currentTarget.value || undefined,
                      ),
                    )
                  }
                >
                  <option value="">
                    {port.failure ? "Ends the run as failed" : "Ends the run"}
                  </option>
                  <For each={others()}>{(node) => <option value={node.id}>{node.id}</option>}</For>
                </select>
              </label>
            )}
          </For>
        </fieldset>
      </Show>
      <For each={props.problems.filter((problem) => problem.node_id === props.node.id)}>
        {(problem) => (
          <p class="text-sm text-tone-danger">
            <EngineWords text={problem.message} />
          </p>
        )}
      </For>
    </section>
  );
}

/** The engine's words, its `quoted` ids in mono without their backticks. */
function EngineWords(props: { text: string }) {
  return (
    <>
      {props.text
        .split("`")
        .map((part, index) => (index % 2 === 1 ? <span class="font-mono">{part}</span> : part))}
    </>
  );
}

/** The kinds the palette adds, in the spec's order; a workflow has one start. */
const PALETTE = NODE_KINDS.filter((kind) => kind !== "start");

/** The row over the drawing: a button per kind of node, and undo and redo. */
function GraphToolbar(props: {
  waiting: Waiting | undefined;
  canUndo: boolean;
  canRedo: boolean;
  onAdd: (kind: NodeKind) => void;
  onCancel: () => void;
  onUndo: () => void;
  onRedo: () => void;
}) {
  return (
    <div class="flex flex-col border-b border-line bg-surface">
      <Show when={props.waiting}>
        {(waiting) => (
          <div
            role="status"
            class="flex items-center justify-between gap-2 border-b border-line bg-accent-soft px-3 text-xs"
          >
            <span>
              Pick a kind: it is added after{" "}
              <span class="font-mono">{`${waiting().from} · ${waiting().port}`}</span>
            </span>
            <button
              type="button"
              class="btn btn-ghost shrink-0 px-2 text-sm"
              onClick={props.onCancel}
            >
              Cancel
            </button>
          </div>
        )}
      </Show>
      <div class="flex items-start gap-1 px-1.5 py-1">
        <div
          role="group"
          aria-label="Add a node"
          data-part="node-palette"
          class="flex min-w-0 flex-1 flex-wrap items-center gap-0.5"
        >
          <For each={PALETTE}>
            {(kind) => (
              <button
                type="button"
                class="btn btn-ghost shrink-0 gap-1.5 px-2.5 text-sm"
                aria-label={kindWord(kind)}
                title={`Add a node: ${kindWord(kind)}`}
                onClick={() => props.onAdd(kind)}
              >
                <Icon name={kindIconName(kind)} />
                {/* Words from a small tablet up; a phone shows the icons, named by their label. */}
                <span class="hidden sm:inline">{kindWord(kind)}</span>
              </button>
            )}
          </For>
        </div>
        <button
          type="button"
          class="btn btn-ghost shrink-0 px-0"
          aria-label="Undo"
          title={titleWithKey("Undo", "undo")}
          disabled={!props.canUndo}
          onClick={props.onUndo}
        >
          <Icon name="undo" />
        </button>
        <button
          type="button"
          class="btn btn-ghost shrink-0 px-0"
          aria-label="Redo"
          title={titleWithKey("Redo", "redo")}
          disabled={!props.canRedo}
          onClick={props.onRedo}
        >
          <Icon name="redo" />
        </button>
      </div>
    </div>
  );
}

/** Asked once, before the first change from the graph or the form drops a file's comments. */
function CommentsWarning(props: { onGo: () => void; onKeep: () => void }) {
  return (
    <div
      role="alert"
      data-part="comments-warning"
      class="flex flex-col gap-2 rounded-md border border-line bg-attention-soft px-3 py-2 text-sm"
    >
      <p>
        This file has comments. A change made in the graph or the form writes the YAML again from
        the graph, and the comments are lost. A change typed in the YAML tab keeps them.
      </p>
      <div class="flex flex-wrap gap-2">
        <button type="button" class="btn" onClick={props.onGo}>
          Edit here, drop the comments
        </button>
        <button type="button" class="btn" onClick={props.onKeep}>
          Keep the comments, edit the YAML
        </button>
      </div>
    </div>
  );
}

const tabClass = (on: boolean) =>
  [
    "flex min-h-11 items-center border-b-2 px-3 text-sm font-medium",
    on ? "border-accent text-fg" : "border-transparent text-muted hover:text-fg",
  ].join(" ");

/** Graph or YAML: two views of one workflow. */
function ViewTabs(props: { editor: WorkflowEditor }) {
  const one = (tab: "graph" | "yaml", name: string) => (
    <button
      type="button"
      role="tab"
      aria-selected={props.editor.tab() === tab ? "true" : "false"}
      class={tabClass(props.editor.tab() === tab)}
      onClick={() => props.editor.setTab(tab)}
    >
      {name}
    </button>
  );
  return (
    <div role="tablist" aria-label="View" class="flex border-b border-line">
      {one("graph", "Graph")}
      {one("yaml", "YAML")}
    </div>
  );
}

/** The file name, fixed once the file exists, and the workflow's name. */
function IdAndName(props: { editor: WorkflowEditor; fresh: boolean; draft: WorkflowDraft }) {
  const editor = () => props.editor;
  return (
    <div class="grid gap-3 sm:grid-cols-2">
      <label class={label}>
        <span class="font-medium">File name (the id)</span>
        <input
          class={[field, "font-mono"]}
          value={editor().id()}
          disabled={!props.fresh}
          aria-invalid={validId(editor().id()) ? undefined : "true"}
          onInput={(event) => editor().setId(event.currentTarget.value.trim())}
        />
        <Show when={props.fresh && !validId(editor().id())}>
          <span class="text-xs text-tone-danger">
            Lowercase letters, digits, - and _; not quick.
          </span>
        </Show>
      </label>
      <TextField
        name="Name"
        value={props.draft.name}
        onChange={(name) => editor().editDraft({ ...props.draft, name })}
      />
    </div>
  );
}

/** The drawing with its palette, the row of node buttons, and the picked node's form. */
function GraphTab(props: { editor: WorkflowEditor; draft: WorkflowDraft; wide: boolean }) {
  const editor = () => props.editor;
  const picked = () => props.draft.nodes.find((node) => node.id === editor().selected());
  return (
    <div class="flex flex-col gap-3 lg:flex-row">
      <div class="flex min-w-0 flex-1 flex-col gap-2">
        <div
          ref={(element) => (editor().palette = element)}
          data-part="workflow-canvas"
          class="flex h-[55dvh] min-h-72 flex-col overflow-hidden rounded-md border border-line lg:h-[64dvh]"
        >
          <GraphToolbar
            waiting={editor().waitingFor()}
            canUndo={editor().history().past.length > 0}
            canRedo={editor().history().future.length > 0}
            onAdd={(kind) => editor().addKind(kind)}
            onCancel={() => editor().setWaiting(undefined)}
            onUndo={() => editor().undo()}
            onRedo={() => editor().redo()}
          />
          <Show when={editor().run()}>
            {(known) => (
              <WorkflowView
                run={known()}
                orientation={props.wide ? "auto" : "down"}
                selection={editor().selected()}
                onSelect={(id) => editor().setSelected(id)}
                edit={editor()}
              />
            )}
          </Show>
        </div>
        <NodeButtons editor={editor()} draft={props.draft} />
      </div>
      <div class="flex w-full flex-col gap-3 lg:w-80 lg:shrink-0 xl:w-96">
        <Show
          when={picked()}
          fallback={<p class="text-sm text-muted">Pick a node to edit it, or add one.</p>}
        >
          {(node) => (
            <NodeForm
              draft={props.draft}
              node={node()}
              problems={editor().problemList()}
              onDraft={(next) => editor().editDraft(next)}
              onSelect={(id) => editor().setSelected(id)}
              onRemove={(id) => editor().remove(id)}
            />
          )}
        </Show>
      </div>
    </div>
  );
}

/** One button per node: picking from a list, by keyboard or on a phone. */
function NodeButtons(props: { editor: WorkflowEditor; draft: WorkflowDraft }) {
  const labelId = createUniqueId();
  return (
    <div class="flex flex-col gap-1">
      <span id={labelId} class="text-xs text-muted">
        Nodes
      </span>
      <div class="flex flex-wrap items-center gap-2" role="group" aria-labelledby={labelId}>
        <For each={props.draft.nodes}>
          {(node) => (
            <NodeButton
              id={node.id}
              problems={props.editor.problems(node.id).length}
              picked={props.editor.selected() === node.id}
              onPick={() => props.editor.setSelected(node.id)}
            />
          )}
        </For>
      </div>
    </div>
  );
}

/** A node by its id; one the engine refuses something about says how many problems. */
function NodeButton(props: { id: string; problems: number; picked: boolean; onPick: () => void }) {
  return (
    <button
      type="button"
      class={["btn gap-1.5", props.problems > 0 && "border-tone-danger"]}
      aria-label={props.id}
      aria-pressed={props.picked ? "true" : "false"}
      onClick={() => props.onPick()}
    >
      <span class="font-mono">{props.id}</span>
      <Show when={props.problems > 0}>
        <span class="text-xs text-tone-danger">
          {props.problems === 1 ? "1 problem" : `${props.problems} problems`}
        </span>
      </Show>
    </button>
  );
}

/** The YAML itself. */
function YamlTab(props: { editor: WorkflowEditor }) {
  const yamlId = createUniqueId();
  return (
    <label for={yamlId} class={label}>
      <span class="sr-only">YAML</span>
      <textarea
        id={yamlId}
        data-part="workflow-yaml"
        class="field min-h-[50dvh] px-3 py-2 font-mono text-sm"
        spellcheck={false}
        value={props.editor.yaml()}
        onInput={(event) => props.editor.editYaml(event.currentTarget.value)}
      />
    </label>
  );
}

/** What the engine says: it accepts the workflow, or each problem, which picks its node. */
function Problems(props: { editor: WorkflowEditor }) {
  const editor = () => props.editor;
  return (
    <section
      aria-label="Validation"
      class="flex flex-col gap-1 text-sm"
      data-part="workflow-problems"
    >
      <Show
        when={editor().problemList().length > 0}
        fallback={<p class="text-tone-success">The engine accepts this workflow.</p>}
      >
        <p class="font-medium text-tone-danger">The engine refuses it:</p>
        <ul class="flex flex-col gap-1">
          <For each={editor().problemList()}>
            {(problem) => (
              <li class="text-tone-danger">
                <Show
                  when={problem.node_id}
                  fallback={
                    <span>
                      <EngineWords text={problem.message} />
                    </span>
                  }
                >
                  {(nodeId) => (
                    <button
                      type="button"
                      class="text-left underline"
                      onClick={() => {
                        editor().setTab("graph");
                        editor().setSelected(nodeId());
                      }}
                    >
                      <EngineWords text={problem.message} />
                    </button>
                  )}
                </Show>
              </li>
            )}
          </For>
        </ul>
      </Show>
    </section>
  );
}

/** Review and save, and what the last save said. */
function SaveBar(props: { editor: WorkflowEditor; canSave: boolean }) {
  const editor = () => props.editor;
  return (
    <div class="flex flex-wrap items-center gap-2 border-t border-line pt-3">
      <button
        type="button"
        class="btn btn-primary"
        disabled={!props.canSave}
        onClick={() => editor().setReviewing(true)}
      >
        Review and save
      </button>
      <Show when={savingWords(editor().saving())}>
        {(words) => (
          <p
            role="status"
            class={[
              "text-sm",
              editor().saving().status === "error" ? "text-tone-danger" : "text-tone-success",
            ]}
          >
            {words()}
          </p>
        )}
      </Show>
    </div>
  );
}

/** The change as a diff against the file as read, then Save or Save and commit. */
function Review(props: { editor: WorkflowEditor }) {
  const editor = () => props.editor;
  const busy = () => editor().saving().status === "saving";
  return (
    <section aria-label="Review the change" data-part="workflow-review" class="flex flex-col gap-2">
      <p class="text-sm">
        {editor().original() === "" ? "A new file" : "The change to the file"} in the home repo's
        <span class="font-mono"> .calin/workflows</span>. Nothing is pushed.
      </p>
      <div class="h-80 overflow-hidden rounded-md border border-line">
        <DiffView
          label={editor().id()}
          path={`.calin/workflows/${editor().id()}.yaml`}
          original={editor().original()}
          modified={editor().yaml()}
          layout="unified"
        />
      </div>
      <div class="flex flex-wrap justify-end gap-2">
        <button type="button" class="btn" onClick={() => editor().setReviewing(false)}>
          Keep editing
        </button>
        <button
          type="button"
          class="btn"
          disabled={busy()}
          onClick={() => void editor().save(false)}
        >
          Save
        </button>
        <button
          type="button"
          class="btn"
          disabled={busy()}
          onClick={() => void editor().save(true)}
        >
          Save and commit
        </button>
      </div>
    </section>
  );
}

/** `/workflows/:id`: edit a workflow of the home repo, or make one (`new`, `?from=` to copy). */
export default function WorkflowEditorPage() {
  const app = useContext(AppContext);
  const params = useParams<{ id: string }>();
  const [search] = useSearchParams<{ from: string }>();
  const fresh = params.id === "new";
  const wide = createMediaQuery(WIDE_QUERY);
  const editor = new WorkflowEditor(app, fresh ? "" : params.id);

  onSettled(() => {
    const undoKey = onCommand("undo", () => editor.undo());
    const redoKey = onCommand("redo", () => editor.redo());
    app.loadSettings();
    if (!fresh) editor.open(params.id, false);
    else if (search.from) editor.open(search.from, true);
    else editor.applyDraft(blankDraft("New workflow"));
    return () => {
      editor.dispose();
      undoKey();
      redoKey();
    };
  });

  const homeRepoMissing = () => {
    const state = app.settings();
    return state.status === "ready" && !state.settings.home_repo;
  };
  const canSave = () =>
    validId(editor.id()) &&
    editor.problemList().length === 0 &&
    editor.yaml().trim() !== "" &&
    !homeRepoMissing();

  createEffect(
    () => editor.yaml(),
    () => editor.forgetSaved(),
  );

  return (
    <section class="min-h-0 flex-1 overflow-y-auto overscroll-contain [scrollbar-gutter:stable]">
      <div class="mx-auto flex w-full max-w-7xl flex-col gap-4 px-3 py-3 lg:px-4 lg:py-6">
        <header class="flex flex-wrap items-center gap-2">
          <a href="/settings" aria-label="Back to settings" class="btn btn-ghost px-0">
            <span aria-hidden="true">←</span>
          </a>
          <h1 class="flex-1 text-xl font-semibold">
            {fresh ? "New workflow" : `Workflow ${params.id}`}
          </h1>
        </header>
        <Show when={homeRepoMissing()}>
          <p role="alert" class="rounded-md border border-line bg-attention-soft px-3 py-2 text-sm">
            No home repo is set: workflows are files in the home repo. Set one in Settings to save.
          </p>
        </Show>
        <Show when={editor.loadError()}>
          {(message) => (
            <p role="alert" class="text-sm text-tone-danger">
              {message()}
            </p>
          )}
        </Show>
        <Show when={editor.draft()}>
          {(current) => (
            <>
              <IdAndName editor={editor} fresh={fresh} draft={current()} />
              <Show when={editor.held()}>
                <CommentsWarning
                  onGo={() => editor.dropComments()}
                  onKeep={() => editor.keepComments()}
                />
              </Show>
              <ViewTabs editor={editor} />
              <Show when={editor.tab() === "graph"} fallback={<YamlTab editor={editor} />}>
                <GraphTab editor={editor} draft={current()} wide={wide()} />
              </Show>
            </>
          )}
        </Show>
        <Problems editor={editor} />
        <SaveBar editor={editor} canSave={canSave()} />
        <Show when={editor.reviewing()}>
          <Review editor={editor} />
        </Show>
      </div>
    </section>
  );
}
