import { useParams, useSearchParams } from "@solidjs/router";
import {
  createEffect,
  createMemo,
  createSignal,
  createUniqueId,
  For,
  onSettled,
  Show,
  useContext,
} from "solid-js";
import type { JSX } from "@solidjs/web";
import type { WorkflowProblem } from "../gen/WorkflowProblem";
import { errorMessage } from "../lib/errors";
import { createMediaQuery, WIDE_QUERY } from "../lib/media";
import { kindWord, NODE_KINDS, startRun } from "../lib/workflow";
import {
  addNode,
  blankDraft,
  draftFrom,
  draftGraph,
  portsOf,
  removeNode,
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

// The workflow editor: workspace spec, section 4.

const ID_PATTERN = /^[a-z0-9][a-z0-9_-]{0,63}$/;
const validId = (id: string): boolean => ID_PATTERN.test(id) && id !== "quick";
/** How long typing rests before the engine is asked. */
const CHECK_DELAY_MS = 300;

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
}) {
  const set = (fieldName: string, value: unknown) =>
    props.onDraft(setField(props.draft, props.node.id, fieldName, value));
  const others = () => props.draft.nodes.filter((node) => node.id !== props.node.id);
  return (
    <section aria-label={`Node ${props.node.id}`} class="flex flex-col gap-3" data-part="node-form">
      <div class="flex items-center justify-between gap-2">
        <h2 class="font-medium">{kindWord(props.node.type)}</h2>
        <Show when={props.node.type !== "start"}>
          <button
            type="button"
            class="btn text-tone-danger"
            onClick={() => {
              props.onDraft(removeNode(props.draft, props.node.id));
              props.onSelect(undefined);
            }}
          >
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
        {(problem) => <p class="text-sm text-tone-danger">{problem.message}</p>}
      </For>
    </section>
  );
}

type Saving =
  | { status: "idle" }
  | { status: "saving" }
  | { status: "saved"; words: string }
  | { status: "error"; message: string };

/** `/workflows/:id`: edit a workflow of the home repo, or make one (`new`, `?from=` to copy). */
export default function WorkflowEditorPage() {
  const app = useContext(AppContext);
  const params = useParams<{ id: string }>();
  const [search] = useSearchParams<{ from: string }>();
  const fresh = params.id === "new";
  const wide = createMediaQuery(WIDE_QUERY);
  const yamlId = createUniqueId();

  const [id, setId] = createSignal(fresh ? "" : params.id);
  const [draft, setDraft] = createSignal<WorkflowDraft>();
  const [yaml, setYaml] = createSignal("");
  const [original, setOriginal] = createSignal("");
  const [problems, setProblems] = createSignal<readonly WorkflowProblem[]>([]);
  const [loadError, setLoadError] = createSignal<string>();
  const [tab, setTab] = createSignal<"graph" | "yaml">("graph");
  const [selected, setSelected] = createSignal<string>();
  const [reviewing, setReviewing] = createSignal(false);
  const [saving, setSaving] = createSignal<Saving>({ status: "idle" });
  const [adding, setAdding] = createSignal<NodeKind>("agent");

  let timer: ReturnType<typeof setTimeout> | undefined;
  let asked = 0;
  /** Asks the engine, the newest question winning; `from` says which form is the reader's. */
  function ask(from: "draft" | "yaml"): void {
    clearTimeout(timer);
    // Any answer still on its way is about an older text from now on.
    const mine = ++asked;
    timer = setTimeout(() => {
      const request = from === "draft" ? { draft: draft() } : { yaml: yaml() };
      app.checkWorkflow(request).then(
        (answer) => {
          if (mine !== asked) return;
          setProblems(answer.problems);
          if (from === "draft") setYaml(answer.yaml);
          else {
            const read = draftFrom(answer.draft);
            if (read) setDraft(read);
          }
        },
        (reason: unknown) => {
          if (mine === asked)
            setProblems([
              { node_id: null, edge_index: null, line: null, message: errorMessage(reason) },
            ]);
        },
      );
    }, CHECK_DELAY_MS);
  }

  const editDraft = (next: WorkflowDraft) => {
    setDraft(next);
    ask("draft");
  };
  const editYaml = (next: string) => {
    setYaml(next);
    ask("yaml");
  };

  function start(text: string, name?: string): void {
    app.checkWorkflow({ yaml: text }).then(
      (answer) => {
        const read = draftFrom(answer.draft);
        if (read && name !== undefined) {
          editDraft({ ...read, name });
        } else {
          setYaml(text);
          setProblems(answer.problems);
          if (read) setDraft(read);
        }
      },
      (reason: unknown) => setLoadError(errorMessage(reason)),
    );
  }

  onSettled(() => {
    app.loadSettings();
    const from = search.from;
    if (!fresh) {
      app.workflowSource(params.id).then(
        (source) => {
          setOriginal(source.yaml);
          start(source.yaml);
        },
        (reason: unknown) => setLoadError(errorMessage(reason)),
      );
    } else if (from) {
      app.workflowSource(from).then(
        (source) => {
          setId(`${from}-copy`);
          start(source.yaml, `Copy of ${from}`);
        },
        (reason: unknown) => setLoadError(errorMessage(reason)),
      );
    } else {
      editDraft(blankDraft("New workflow"));
    }
    return () => clearTimeout(timer);
  });

  const homeRepoMissing = () => {
    const state = app.settings();
    return state.status === "ready" && !state.settings.home_repo;
  };
  const run = createMemo(() => {
    const current = draft();
    if (!current) return undefined;
    return startRun({
      type: "workflow_started",
      workflow_id: id() || "new",
      name: current.name,
      graph: draftGraph(current),
      budget_usd: current.budget_usd ?? null,
    });
  });
  const selectedNode = () => draft()?.nodes.find((node) => node.id === selected());
  const canSave = () =>
    validId(id()) && problems().length === 0 && yaml().trim() !== "" && !homeRepoMissing();

  createEffect(
    () => yaml(),
    () => {
      setSaving((current) => (current.status === "saved" ? { status: "idle" } : current));
    },
  );

  async function save(commit: boolean): Promise<void> {
    setSaving({ status: "saving" });
    try {
      const saved = await app.saveWorkflow(id(), { yaml: yaml(), commit });
      setOriginal(yaml());
      setReviewing(false);
      const committed = saved.commit === null ? "" : ` and committed (${saved.commit.slice(0, 7)})`;
      setSaving({ status: "saved", words: `Saved to ${saved.path}${committed}.` });
    } catch (reason) {
      setSaving({ status: "error", message: errorMessage(reason) });
    }
  }

  const tabClass = (on: boolean) =>
    [
      "flex min-h-11 items-center border-b-2 px-3 text-sm font-medium",
      on ? "border-accent text-fg" : "border-transparent text-muted hover:text-fg",
    ].join(" ");

  return (
    <section class="min-h-0 flex-1 overflow-y-auto overscroll-contain">
      <div class="mx-auto flex w-full max-w-5xl flex-col gap-4 px-3 py-3 lg:px-4 lg:py-6">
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
        <Show when={loadError()}>
          {(message) => (
            <p role="alert" class="text-sm text-tone-danger">
              {message()}
            </p>
          )}
        </Show>
        <Show when={draft()}>
          {(current) => (
            <>
              <div class="grid gap-3 sm:grid-cols-2">
                <label class={label}>
                  <span class="font-medium">File name (the id)</span>
                  <input
                    class={[field, "font-mono"]}
                    value={id()}
                    disabled={!fresh}
                    aria-invalid={validId(id()) ? undefined : "true"}
                    onInput={(event) => setId(event.currentTarget.value.trim())}
                  />
                  <Show when={fresh && !validId(id())}>
                    <span class="text-xs text-tone-danger">
                      Lowercase letters, digits, - and _; not quick.
                    </span>
                  </Show>
                </label>
                <TextField
                  name="Name"
                  value={current().name}
                  onChange={(name) => editDraft({ ...current(), name })}
                />
              </div>
              <div role="tablist" aria-label="View" class="flex border-b border-line">
                <button
                  type="button"
                  role="tab"
                  aria-selected={tab() === "graph" ? "true" : "false"}
                  class={tabClass(tab() === "graph")}
                  onClick={() => setTab("graph")}
                >
                  Graph
                </button>
                <button
                  type="button"
                  role="tab"
                  aria-selected={tab() === "yaml" ? "true" : "false"}
                  class={tabClass(tab() === "yaml")}
                  onClick={() => setTab("yaml")}
                >
                  YAML
                </button>
              </div>
              <Show
                when={tab() === "graph"}
                fallback={
                  <label for={yamlId} class={label}>
                    <span class="sr-only">YAML</span>
                    <textarea
                      id={yamlId}
                      data-part="workflow-yaml"
                      class="field min-h-[50dvh] px-3 py-2 font-mono text-sm"
                      spellcheck={false}
                      value={yaml()}
                      onInput={(event) => editYaml(event.currentTarget.value)}
                    />
                  </label>
                }
              >
                <div class="flex flex-col gap-3 lg:flex-row">
                  <div class="flex min-w-0 flex-1 flex-col gap-2">
                    <div class="relative h-[45dvh] min-h-64 overflow-hidden rounded-md border border-line lg:h-[60dvh]">
                      <Show when={run()}>
                        {(known) => (
                          <WorkflowView
                            run={known()}
                            orientation={wide() ? "across" : "down"}
                            selection={selected()}
                            onSelect={setSelected}
                          />
                        )}
                      </Show>
                    </div>
                    <div class="flex flex-wrap items-center gap-2" role="group" aria-label="Nodes">
                      <For each={current().nodes}>
                        {(node) => (
                          <button
                            type="button"
                            class={[
                              "btn font-mono",
                              problems().some((p) => p.node_id === node.id) && "border-tone-danger",
                            ]}
                            aria-pressed={selected() === node.id ? "true" : "false"}
                            onClick={() => setSelected(node.id)}
                          >
                            {node.id}
                          </button>
                        )}
                      </For>
                    </div>
                    <div class="flex flex-wrap items-center gap-2">
                      <select
                        class={[field, "w-auto"]}
                        aria-label="Kind of node to add"
                        value={adding()}
                        onChange={(event) => setAdding(event.currentTarget.value as NodeKind)}
                      >
                        <For each={NODE_KINDS.filter((kind) => kind !== "start")}>
                          {(kind) => <option value={kind}>{kindWord(kind)}</option>}
                        </For>
                      </select>
                      <button
                        type="button"
                        class="btn"
                        onClick={() => {
                          const added = addNode(current(), adding());
                          editDraft(added.draft);
                          setSelected(added.id);
                        }}
                      >
                        Add node
                      </button>
                    </div>
                  </div>
                  <div class="flex w-full flex-col gap-3 lg:w-80">
                    <Show
                      when={selectedNode()}
                      fallback={
                        <p class="text-sm text-muted">Pick a node to edit it, or add one.</p>
                      }
                    >
                      {(node) => (
                        <NodeForm
                          draft={current()}
                          node={node()}
                          problems={problems()}
                          onDraft={editDraft}
                          onSelect={setSelected}
                        />
                      )}
                    </Show>
                  </div>
                </div>
              </Show>
            </>
          )}
        </Show>
        <section
          aria-label="Validation"
          class="flex flex-col gap-1 text-sm"
          data-part="workflow-problems"
        >
          <Show
            when={problems().length > 0}
            fallback={<p class="text-tone-success">The engine accepts this workflow.</p>}
          >
            <p class="font-medium text-tone-danger">The engine refuses it:</p>
            <ul class="flex flex-col gap-1">
              <For each={problems()}>
                {(problem) => (
                  <li class="text-tone-danger">
                    <Show when={problem.node_id} fallback={<span>{problem.message}</span>}>
                      {(nodeId) => (
                        <button
                          type="button"
                          class="text-left underline"
                          onClick={() => {
                            setTab("graph");
                            setSelected(nodeId());
                          }}
                        >
                          {problem.message}
                        </button>
                      )}
                    </Show>
                  </li>
                )}
              </For>
            </ul>
          </Show>
        </section>
        <div class="flex flex-wrap items-center gap-2 border-t border-line pt-3">
          <button
            type="button"
            class="btn btn-primary"
            disabled={!canSave()}
            onClick={() => setReviewing(true)}
          >
            Review and save
          </button>
          <Show when={saving()}>
            {(state) => (
              <Show when={state().status === "saved" || state().status === "error"}>
                <p
                  role="status"
                  class={
                    state().status === "error"
                      ? "text-sm text-tone-danger"
                      : "text-sm text-tone-success"
                  }
                >
                  {(() => {
                    const now = state();
                    return now.status === "saved"
                      ? now.words
                      : now.status === "error"
                        ? now.message
                        : "";
                  })()}
                </p>
              </Show>
            )}
          </Show>
        </div>
        <Show when={reviewing()}>
          <section
            aria-label="Review the change"
            data-part="workflow-review"
            class="flex flex-col gap-2"
          >
            <p class="text-sm">
              {original() === "" ? "A new file" : "The change to the file"} in the home repo's
              <span class="font-mono"> .calin/workflows</span>. Nothing is pushed.
            </p>
            <div class="h-80 overflow-hidden rounded-md border border-line">
              <DiffView
                label={id()}
                path={`.calin/workflows/${id()}.yaml`}
                original={original()}
                modified={yaml()}
                layout="unified"
              />
            </div>
            <div class="flex flex-wrap justify-end gap-2">
              <button type="button" class="btn" onClick={() => setReviewing(false)}>
                Keep editing
              </button>
              <button
                type="button"
                class="btn"
                disabled={saving().status === "saving"}
                onClick={() => void save(false)}
              >
                Save
              </button>
              <button
                type="button"
                class="btn"
                disabled={saving().status === "saving"}
                onClick={() => void save(true)}
              >
                Save and commit
              </button>
            </div>
          </section>
        </Show>
      </div>
    </section>
  );
}
