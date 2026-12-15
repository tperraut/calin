// Settings, Agents: the default runner, model and effort, the fallback at a plan limit, the
// team (lead role, children at once and levels), and the roles (docs/guide.md, "Effort", "When a
// plan runs out", "Roles"; Settings.roles).
import type { CatalogEntry } from "@calin/client/gen/CatalogEntry";
import type { Effort } from "@calin/client/gen/Effort";
import type { PromptFor } from "@calin/client/gen/PromptFor";
import type { Role } from "@calin/client/gen/Role";
import type { RunnerInfo } from "@calin/client/gen/RunnerInfo";
import type { RunnerModel } from "@calin/client/gen/RunnerModel";
import { useNavigate } from "@solidjs/router";
import { createMemo, createSignal, For, onSettled, Show, useContext } from "solid-js";
import { href } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { useAddress } from "../../app/useAddress";
import { Button } from "../../ui/Button";
import { Editors } from "../details/OpenIn";
import { CatalogFileDialog } from "./CatalogFileDialog";
import { entryParam, parseEntryParam, SOURCES, type EntryId } from "./catalogEntry";
import { EFFORTS, runnerLabel } from "../../model/choices";
import { Card, Choice, Field, Page } from "../../ui/Form";
import { Check } from "../../ui/Check";
import { Note, NumberInput, SaveBar, TextArea, TextInput, WhenLoaded } from "./controls";
import { moved, newRole, pairLabel, samePair, withEntry, withMissingDefaults } from "./model";
import { useSettingsStore, type SettingsStore } from "./store";

/** The runners this server has, with their models. Empty until the server answers. */
function useRunners() {
  const { api } = useContext(AppDataContext);
  const [runners, setRunners] = createSignal<readonly RunnerInfo[]>([]);
  onSettled(() => {
    api.listRunners().then(setRunners, () => undefined);
  });
  return runners;
}

/** What Claude Code finds in its folders on this machine. Undefined until the server answers. */
function useCatalog() {
  const { api } = useContext(AppDataContext);
  const [entries, setEntries] = createSignal<readonly CatalogEntry[] | undefined>(undefined);
  onSettled(() => {
    api.listCatalog().then(setEntries, () => undefined);
  });
  return entries;
}

const CLI_DEFAULT = "CLI default";

const KINDS: readonly { kind: CatalogEntry["kind"]; title: string; prefix: string }[] = [
  { kind: "agent", title: "Agents", prefix: "" },
  { kind: "skill", title: "Skills", prefix: "/" },
  { kind: "command", title: "Slash commands", prefix: "/" },
];

/** One runner: its default model and effort, as buttons. */
function RunnerDefaults(props: { runner: RunnerInfo; store: SettingsStore }) {
  const draft = () => props.store.draft();
  const model = () => draft()?.default_models[props.runner.id];
  const effort = () => draft()?.default_efforts?.[props.runner.id];
  return (
    <>
      <Field
        label={`Default model for ${runnerLabel(props.runner.id)}`}
        hint={
          props.runner.signed_in === false
            ? "Not signed in on the computer where Calin runs."
            : undefined
        }
      >
        <Choice
          label={`Default model for ${runnerLabel(props.runner.id)}`}
          value={model() ?? ""}
          options={[
            { value: "", label: CLI_DEFAULT },
            ...props.runner.models.map((one) => ({ value: one.id, label: one.label })),
          ]}
          onChange={(value) =>
            props.store.edit({
              default_models: withEntry(
                draft()?.default_models,
                props.runner.id,
                value === "" ? undefined : value,
              ),
            })
          }
        />
      </Field>
      <Field
        label={`Default effort for ${runnerLabel(props.runner.id)}`}
        hint="For tasks that name none."
      >
        <Choice<Effort | "">
          label={`Default effort for ${runnerLabel(props.runner.id)}`}
          value={effort() ?? ""}
          options={[{ value: "", label: CLI_DEFAULT }, ...EFFORTS]}
          onChange={(value) =>
            props.store.edit({
              default_efforts: withEntry(
                draft()?.default_efforts,
                props.runner.id,
                value === "" ? undefined : value,
              ),
            })
          }
        />
      </Field>
    </>
  );
}

/** The fallback: on or off, the order each pair is tried in, and the pairs that can be added. */
function Fallback(props: { store: SettingsStore; runners: readonly RunnerInfo[] }) {
  const fallback = () => props.store.draft()?.fallback ?? { enabled: false, order: [] };
  const change = (next: Partial<ReturnType<typeof fallback>>) =>
    props.store.edit({ fallback: { ...fallback(), ...next } });
  const addable = (): RunnerModel[] =>
    props.runners
      .flatMap((runner) => [
        { runner: runner.id, model: null },
        ...runner.models.map((one) => ({ runner: runner.id, model: one.id })),
      ])
      .filter((pair) => !fallback().order.some((known) => samePair(known, pair)));
  return (
    <Card title="Fallback at a plan limit">
      <Field
        label="Automatic fallback"
        hint="When a plan limit is reached, another agent takes over."
      >
        <Check
          label="On"
          checked={fallback().enabled}
          onChange={(enabled) => change({ enabled })}
        />
      </Field>
      <Field label="Fallback order" hint="Agents take over in this order, each tried once.">
        <Show when={fallback().order.length === 0}>
          <span class="text-muted">None yet.</span>
        </Show>
        <For each={fallback().order}>
          {(pair, index) => (
            <div class="flex flex-wrap items-center gap-2">
              <span class="font-code text-mono text-muted">{index() + 1}</span>
              <span class="min-w-0 flex-1">{pairLabel(pair)}</span>
              <Button
                size="small"
                disabled={index() === 0}
                onClick={() => change({ order: moved(fallback().order, index(), -1) })}
              >
                Up
              </Button>
              <Button
                size="small"
                disabled={index() === fallback().order.length - 1}
                onClick={() => change({ order: moved(fallback().order, index(), 1) })}
              >
                Down
              </Button>
              <Button
                size="small"
                onClick={() =>
                  change({ order: fallback().order.filter((_, at) => at !== index()) })
                }
              >
                Remove
              </Button>
            </div>
          )}
        </For>
        <Show when={addable().length > 0}>
          <div class="text-small text-muted">Add an agent:</div>
          <div class="flex flex-wrap gap-2">
            <For each={addable()}>
              {(pair) => (
                <Button size="small" onClick={() => change({ order: [...fallback().order, pair] })}>
                  + {pairLabel(pair)}
                </Button>
              )}
            </For>
          </div>
        </Show>
      </Field>
    </Card>
  );
}

const openHref = (entry: EntryId): string =>
  href({ view: "settings", page: "agents", open: entryParam(entry) });

/** Every agent, skill and slash command Claude Code finds, with its description. */
function Catalog(props: { entries: readonly CatalogEntry[] | undefined }) {
  const address = useAddress();
  const navigate = useNavigate();
  // The open entry is in the address: a reload or a shared link opens it again.
  const open = createMemo(() => {
    const here = address();
    return here.view === "settings" && here.open !== undefined
      ? parseEntryParam(here.open)
      : undefined;
  });
  return (
    <Card title="Agents and skills" count={props.entries?.length}>
      <Show
        when={props.entries && props.entries.length > 0}
        fallback={
          <Note>
            {props.entries === undefined
              ? "Reading Claude Code's folders…"
              : "None found in Claude Code's folders on the computer where Calin runs."}
          </Note>
        }
      >
        <For each={KINDS}>
          {(group) => (
            <Show when={props.entries?.some((entry) => entry.kind === group.kind)}>
              <div class="border-t border-line first:border-t-0">
                <div class="px-4 pt-3 text-caption uppercase text-muted">{group.title}</div>
                <For each={props.entries?.filter((entry) => entry.kind === group.kind)}>
                  {(entry) => (
                    <div class="px-4 py-3">
                      <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
                        <a
                          href={openHref(entry)}
                          class="min-w-0 break-words font-code text-mono font-medium text-accent"
                        >
                          {group.prefix}
                          {entry.name}
                        </a>
                        <span class="text-small text-muted">{SOURCES[entry.source]}</span>
                        <span class="flex-1" />
                        <Editors path={entry.path ?? undefined} plain />
                        <Button size="small" href={openHref(entry)}>
                          Open
                        </Button>
                      </div>
                      <Show when={entry.description !== ""}>
                        <p class="m-0 mt-1 line-clamp-2 text-small text-muted">
                          {entry.description}
                        </p>
                      </Show>
                    </div>
                  )}
                </For>
              </div>
            </Show>
          )}
        </For>
      </Show>
      <Show when={open()}>
        {(id) => (
          <CatalogFileDialog
            id={id()}
            entry={props.entries?.find((entry) => entryParam(entry) === entryParam(id()))}
            onClose={() => navigate(href({ view: "settings", page: "agents" }), { replace: true })}
          />
        )}
      </Show>
    </Card>
  );
}

/** The whole system prompt a saved role is given, as the lead of a task or as a child. */
function RolePromptPreview(props: { name: string }) {
  const { api } = useContext(AppDataContext);
  const [as, setAs] = createSignal<PromptFor>("lead");
  const [text, setText] = createSignal<string | undefined>(undefined);
  const read = (wanted: PromptFor) => {
    setAs(wanted);
    setText(undefined);
    api.readRolePrompt(props.name, wanted).then(
      (prompt) => setText(prompt.text),
      () => setText("This role is not saved yet: save the settings to see what it is told."),
    );
  };
  onSettled(() => read("lead"));
  return (
    <div class="flex flex-col gap-2">
      <Choice<PromptFor>
        label="Told as"
        value={as()}
        options={[
          { value: "lead", label: "The lead" },
          { value: "child", label: "A child" },
        ]}
        onChange={read}
      />
      <div class="text-small text-muted">
        From the saved settings, before any repo is attached. Save to see your edits.
      </div>
      <pre class="m-0 max-h-96 overflow-auto whitespace-pre-wrap break-words rounded-sm border border-line p-3 font-code text-mono">
        {text() ?? "Reading…"}
      </pre>
    </div>
  );
}

/** One role as a row; Edit opens its fields under it. */
function RoleRow(props: {
  roles: readonly Role[];
  index: number;
  runners: readonly RunnerInfo[];
  catalog: readonly CatalogEntry[] | undefined;
  defaults: readonly Role[];
  leadRole: string | undefined;
  store: SettingsStore;
}) {
  const [open, setOpen] = createSignal(false);
  const [preview, setPreview] = createSignal(false);
  const role = (): Role => props.roles[props.index] as Role;
  const original = () => props.defaults.find((one) => one.name === role().name);
  // The server fills this in; a role added here waits for it: only the lead role may.
  const mayDispatch = () => role().can_dispatch ?? role().name === props.leadRole;
  const set = (patch: Partial<Role>) =>
    props.store.edit({
      roles: props.roles.map((one, at) => (at === props.index ? { ...one, ...patch } : one)),
    });
  const runner = () => props.runners.find((one) => one.id === role().runner);
  // The agents Claude Code has, and the role's own when the catalog no longer lists it.
  const agents = () => {
    const names = (props.catalog ?? [])
      .filter((one) => one.kind === "agent")
      .map((one) => one.name);
    const options = names.map((name) => ({ value: name, label: name }));
    const chosen = role().agent;
    if (chosen && !names.includes(chosen)) {
      options.push({ value: chosen, label: `${chosen} (not found)` });
    }
    return options;
  };
  // The server writes an unset runner, model or effort as null, though the type says absent.
  const runsOn = () => {
    const current = role();
    if (current.runner === undefined || current.runner === null) return "The task's own runner";
    return pairLabel({ runner: current.runner, model: current.model ?? null });
  };
  return (
    <div class="border-t border-line px-4 py-3 first:border-t-0">
      <div class="flex flex-wrap items-center gap-x-4 gap-y-1">
        <span class="w-24 flex-none font-medium text-accent">{role().name}</span>
        <span class="min-w-0 flex-1 text-small text-muted">
          {runsOn()}
          {role().effort ? ` · ${role().effort} effort` : ""}
          {role().agent ? ` · agent ${role().agent}` : ""}
        </span>
        <Button size="small" selected={open()} onClick={() => setOpen(!open())}>
          {open() ? "Close" : "Edit"}
        </Button>
      </div>
      <p class="m-0 mt-1 line-clamp-2 text-small text-muted">
        {role().description === "" ? role().instructions : role().description}
      </p>
      <Show when={open()}>
        <div class="mt-3 flex flex-col gap-3">
          <Field label="When to dispatch it" hint="What a lead reads to choose this role.">
            <TextInput
              label={`When to dispatch ${role().name}`}
              value={role().description}
              onInput={(description) => set({ description })}
            />
          </Field>
          <Field
            label="Model and effort hint"
            hint="Advice the lead weighs when it chooses a runner, model and effort for this role. Setting them below decides instead."
          >
            <TextInput
              label={`Model and effort hint of ${role().name}`}
              value={role().hint}
              onInput={(hint) => set({ hint })}
            />
          </Field>
          <Field
            label="May dispatch"
            hint="A child in this role may start children of its own. A task's lead always may."
          >
            <Choice<"yes" | "no">
              label={`${role().name} may dispatch`}
              value={mayDispatch() ? "yes" : "no"}
              options={[
                { value: "yes", label: "Yes" },
                { value: "no", label: "No" },
              ]}
              onChange={(value) => set({ can_dispatch: value === "yes" })}
            />
          </Field>
          <Choice
            label={`Runner of ${role().name}`}
            value={role().runner ?? ""}
            options={[
              { value: "", label: "Task's own" },
              ...props.runners.map((one) => ({ value: one.id, label: runnerLabel(one.id) })),
            ]}
            onChange={(value) =>
              set({ runner: value === "" ? undefined : value, model: undefined })
            }
          />
          <Show when={runner()}>
            {(chosen) => (
              <Choice
                label={`Model of ${role().name}`}
                value={role().model ?? ""}
                options={[
                  { value: "", label: CLI_DEFAULT },
                  ...chosen().models.map((one) => ({ value: one.id, label: one.label })),
                ]}
                onChange={(value) => set({ model: value === "" ? undefined : value })}
              />
            )}
          </Show>
          <Choice<Effort | "">
            label={`Effort of ${role().name}`}
            value={role().effort ?? ""}
            options={[{ value: "", label: CLI_DEFAULT }, ...EFFORTS]}
            onChange={(value) => set({ effort: value === "" ? undefined : value })}
          />
          <Show when={props.catalog !== undefined && agents().length > 0}>
            <div class="text-small text-muted">
              Claude Code agent (when the role runs on Claude):
            </div>
            <Choice
              label={`Agent of ${role().name}`}
              value={role().agent ?? ""}
              options={[{ value: "", label: "None" }, ...agents()]}
              onChange={(value) => set({ agent: value === "" ? undefined : value })}
            />
          </Show>
          <TextArea
            label={`Instructions of ${role().name}`}
            value={role().instructions}
            rows={6}
            onInput={(instructions) => set({ instructions })}
          />
          <div class="flex flex-wrap gap-2">
            <Button size="small" selected={preview()} onClick={() => setPreview(!preview())}>
              {`What ${role().name} is told`}
            </Button>
            <Show when={original()}>
              {(chosen) => (
                <Button size="small" onClick={() => set(chosen())}>
                  {`Reset ${role().name} to its default`}
                </Button>
              )}
            </Show>
            <Button
              size="small"
              onClick={() =>
                props.store.edit({ roles: props.roles.filter((_, at) => at !== props.index) })
              }
            >
              Remove the role
            </Button>
          </div>
          <Show when={preview()}>
            <RolePromptPreview name={role().name} />
          </Show>
        </div>
      </Show>
    </div>
  );
}

/** The roles a task's agents can be started in, and a form for a new one. */
function Roles(props: {
  store: SettingsStore;
  runners: readonly RunnerInfo[];
  catalog: readonly CatalogEntry[] | undefined;
}) {
  const { api } = useContext(AppDataContext);
  const roles = (): readonly Role[] => props.store.draft()?.roles ?? [];
  const [defaults, setDefaults] = createSignal<readonly Role[]>([]);
  onSettled(() => {
    api.listDefaultRoles().then(setDefaults, () => undefined);
  });
  const [name, setName] = createSignal("");
  const taken = () => roles().some((role) => role.name === name().trim());
  const add = () => {
    props.store.edit({ roles: [...roles(), newRole(name().trim())] });
    setName("");
  };
  const missing = () => withMissingDefaults(roles(), defaults()).length > roles().length;
  return (
    <Card title="Roles" count={roles().length}>
      <For each={roles()} keyed={false}>
        {(_, index) => (
          <RoleRow
            roles={roles()}
            index={index}
            runners={props.runners}
            catalog={props.catalog}
            defaults={defaults()}
            leadRole={props.store.draft()?.lead_role ?? undefined}
            store={props.store}
          />
        )}
      </For>
      <Show when={missing()}>
        <div class="border-t border-line px-4 py-3">
          <Button
            size="small"
            onClick={() => props.store.edit({ roles: withMissingDefaults(roles(), defaults()) })}
          >
            Add the missing default roles
          </Button>
        </div>
      </Show>
      <Show when={roles().length === 0}>
        <Note>No roles: every task's agents run on the task's own runner.</Note>
      </Show>
      <div class="flex flex-wrap items-center gap-2 border-t border-line px-4 py-3">
        <div class="min-w-0 flex-1">
          <TextInput
            label="Name of a new role"
            placeholder="New role"
            value={name()}
            onInput={setName}
          />
        </div>
        <Button disabled={name().trim() === "" || taken()} onClick={add}>
          + Add a role
        </Button>
      </div>
    </Card>
  );
}

/** How a task's agents organize: who leads a new task, and how wide and deep its children go. */
function Team(props: { store: SettingsStore }) {
  const draft = () => props.store.draft();
  const names = () =>
    (draft()?.roles ?? []).map((role) => ({ value: role.name, label: role.name }));
  return (
    <Card title="Team">
      <Show when={names().length > 0}>
        <Field
          label="Lead role of new tasks"
          hint="The role a task's first agent takes when the task names none. It chooses the role, runner, model and effort of each child."
        >
          <Choice
            label="Lead role of new tasks"
            value={draft()?.lead_role ?? undefined}
            options={names()}
            onChange={(lead_role) => props.store.edit({ lead_role })}
          />
        </Field>
      </Show>
      <Field
        label="Children at once"
        hint="Child sessions of one session that run at the same time."
      >
        <NumberInput
          label="Children running at once"
          value={draft()?.max_children ?? 4}
          unit="children"
          onChange={(max_children) => props.store.edit({ max_children })}
        />
      </Field>
      <Field
        label="Levels of children"
        hint="How deep a tree of children goes below a task: a session at the last level cannot dispatch."
      >
        <NumberInput
          label="Levels of children"
          value={draft()?.max_depth ?? 3}
          unit="levels"
          onChange={(max_depth) => props.store.edit({ max_depth })}
        />
      </Field>
      <Field
        label="Suggest compaction above"
        hint="When a session exceeds this share of its model's context window, only the root planner can ask it to compact. Use 1 to 100%."
      >
        <NumberInput
          label="Suggest compaction above"
          value={draft()?.compaction_threshold_percent ?? 25}
          unit="%"
          onChange={(compaction_threshold_percent) =>
            props.store.edit({ compaction_threshold_percent })
          }
        />
      </Field>
    </Card>
  );
}

/** `/settings/agents`. */
export function AgentsPage() {
  const store = useSettingsStore();
  const runners = useRunners();
  const catalog = useCatalog();
  return (
    <Page title="Agents">
      <WhenLoaded store={store}>
        {() => (
          <>
            <Card title="Defaults">
              <Field label="Default agent" hint="For a task that names none.">
                <Choice
                  label="Default agent"
                  value={store.draft()?.default_runner ?? ""}
                  options={[
                    { value: "", label: "Server's own" },
                    ...runners().map((one) => ({ value: one.id, label: runnerLabel(one.id) })),
                  ]}
                  onChange={(value) => store.edit({ default_runner: value === "" ? null : value })}
                />
              </Field>
              <For each={runners()}>
                {(runner) => <RunnerDefaults runner={runner} store={store} />}
              </For>
            </Card>
            <Fallback store={store} runners={runners()} />
            <Team store={store} />
            <Roles store={store} runners={runners()} catalog={catalog()} />
            <Catalog entries={catalog()} />
            <SaveBar store={store} />
          </>
        )}
      </WhenLoaded>
    </Page>
  );
}
