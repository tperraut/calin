import { KeyboardSettings } from "../components/KeyboardSettings";
import {
  createMemo,
  createSignal,
  createUniqueId,
  For,
  Match,
  onSettled,
  Show,
  Switch,
  useContext,
} from "solid-js";
import type { JSX } from "@solidjs/web";
import { HttpError } from "@calin/client/api/http";
import { AccessSettings, LoadFailure } from "../components/AccessSettings";
import { BrowserPairing } from "../components/BrowserPairing";
import { FallbackSettings } from "../components/FallbackSettings";
import { BrowsablePath, type ListFolders } from "../components/FolderPicker";
import { AddReposFlow, HOME_SETUP_ANCHOR, HomeSetupFlow } from "../components/HomeSetup";
import { InstallHint, NotificationSettings } from "../components/NotificationSettings";
import { ModelField, PermissionField } from "../components/SessionOptions";
import type { PermissionMode } from "@calin/client/gen/PermissionMode";
import type { RepoSet } from "@calin/client/gen/RepoSet";
import type { RunnerInfo } from "@calin/client/gen/RunnerInfo";
import type { Settings } from "@calin/client/gen/Settings";
import { errorMessage } from "../lib/errors";
import { counted } from "../lib/format";
import { createRequest } from "../lib/request";
import { permissionModes } from "../lib/status";
import { onFormSubmit } from "../lib/submit";
import { themeChoices, themeState } from "../lib/theme";
import { blameSettingsField, settingsFromForm, type SettingsBlame } from "../lib/settings";
import { problemLines, stepCount } from "../lib/workflow";
import {
  AppContext,
  catalogRunners,
  settingsOf,
  type RepoRegistry,
  type WorkflowCatalog,
} from "../state/app";

const EXAMPLE = `# <home repo>/.calin/repos.yaml
repos:
  api: { url: git@github.com:you/api.git }
  web: { url: git@github.com:you/web.git }
sets:
  storefront: [api, web]
`;

const hint = "text-xs text-muted";
const fieldError = "text-sm wrap-break-word text-tone-danger";

type Failure = { message: string; blame: SettingsBlame | undefined };

/** The refusal shown at `field`; `undefined` for the one by the Save button. */
const errorAt = (
  failure: Failure | undefined,
  field: SettingsBlame["field"] | undefined,
): string | undefined => (failure && failure.blame?.field === field ? failure.message : undefined);

/** What a failed save says, and the field it is about. */
function failureOf(error: unknown, sent: Settings): Failure {
  const message = errorMessage(error);
  // Only a 400 is about what was typed (api.rs); anything else is about the request.
  const invalid = error instanceof HttpError && error.status === 400;
  return { message, blame: invalid ? blameSettingsField(message, sent) : undefined };
}

/** The scan root a refusal names, if any. */
const blamedRoot = (failure: Failure | undefined): string | undefined => failure?.blame?.scanRoot;

const withRoot = (roots: readonly string[], path: string): readonly string[] =>
  roots.includes(path) ? roots : [...roots, path];

/** The limit as the field shows it: empty for the server's default. */
const typedNumber = (value: number | null | undefined): string => value?.toString() ?? "";

const invalidIf = (error: string | undefined): "true" | undefined =>
  error === undefined ? undefined : "true";

/** The id of the alert a field points at, while it shows one. */
const describedIf = (error: string | undefined, id: string): string | undefined =>
  error === undefined ? undefined : id;

/** The refusal of one field, under it, named so the field can point at it. */
function FieldError(props: { id: string; message: string | undefined }) {
  return (
    <Show when={props.message}>
      {(message) => (
        <p id={props.id} role="alert" class={fieldError}>
          {message()}
        </p>
      )}
    </Show>
  );
}

/** Picks a folder of the server for a field: the picker's name and how it reads folders. */
type Browse = { list: ListFolders; pickerLabel: string };

/** A path on the server, typed in full or picked with Browse…, with its refusal and its hint. */
function PathField(props: {
  id: string;
  errorId: string;
  label: string;
  placeholder: string;
  value: string;
  error: string | undefined;
  onInput: (value: string) => void;
  /** Adds Browse… beside the field. */
  browse?: Browse;
  children: JSX.Element;
}) {
  const input = () => (
    <input
      id={props.id}
      type="text"
      class="field h-11 w-full min-w-0 px-3 font-mono"
      placeholder={props.placeholder}
      autocomplete="off"
      autocapitalize="off"
      spellcheck={false}
      value={props.value}
      aria-invalid={invalidIf(props.error)}
      aria-describedby={describedIf(props.error, props.errorId)}
      onInput={(event) => props.onInput(event.currentTarget.value)}
    />
  );
  return (
    <div class="flex flex-col gap-1.5">
      <label for={props.id} class="text-sm font-medium">
        {props.label}
      </label>
      <Show when={props.browse} fallback={input()}>
        {(browse) => (
          <BrowsablePath
            value={props.value}
            list={browse().list}
            pickerLabel={browse().pickerLabel}
            onPick={(path) => props.onInput(path)}
          >
            {input()}
          </BrowsablePath>
        )}
      </Show>
      <FieldError id={props.errorId} message={props.error} />
      <p class={hint}>{props.children}</p>
    </div>
  );
}

/** The scan roots: the list, each with its Remove button, and the field that adds one. */
function ScanRoots(props: {
  roots: readonly string[];
  /** The root a refusal names, marked in the list. */
  blamed: string | undefined;
  newRoot: string;
  error: string | undefined;
  inputId: string;
  errorId: string;
  onNewRoot: (value: string) => void;
  onAdd: () => void;
  /** A folder picked with Browse…, added at once. */
  onPick: (root: string) => void;
  onRemove: (root: string) => void;
  list: ListFolders;
}) {
  return (
    <fieldset class="flex flex-col gap-1.5">
      <legend class="mb-1.5 text-sm font-medium">Scan roots</legend>
      <Show
        when={props.roots.length > 0}
        fallback={<p class="text-sm text-muted">No scan root yet.</p>}
      >
        <ul aria-label="Scan roots" class="divide-y divide-line rounded-md border border-line">
          <For each={props.roots}>
            {(root) => (
              <li class="flex items-center gap-2 pl-3">
                <span
                  class={[
                    "min-w-0 flex-1 truncate font-mono text-sm",
                    { "text-tone-danger": props.blamed === root },
                  ]}
                  title={root}
                >
                  {root}
                </span>
                <button
                  type="button"
                  class="btn btn-ghost px-2 text-sm"
                  aria-label={`Remove ${root}`}
                  onClick={() => props.onRemove(root)}
                >
                  Remove
                </button>
              </li>
            )}
          </For>
        </ul>
      </Show>
      <label for={props.inputId} class="sr-only">
        Add a scan root
      </label>
      <BrowsablePath
        value={props.newRoot}
        list={props.list}
        pickerLabel="Choose a scan root"
        selectLabel="Add this folder"
        onPick={(root) => props.onPick(root)}
      >
        <input
          id={props.inputId}
          type="text"
          class="field h-11 min-w-0 flex-1 px-3 font-mono"
          placeholder="/home/you/code"
          autocomplete="off"
          autocapitalize="off"
          spellcheck={false}
          value={props.newRoot}
          aria-invalid={invalidIf(props.error)}
          aria-describedby={describedIf(props.error, props.errorId)}
          onInput={(event) => props.onNewRoot(event.currentTarget.value)}
          onKeyDown={(event) => {
            // Enter adds the path; saving is the button's job.
            if (event.key !== "Enter" || props.newRoot.trim() === "") return;
            event.preventDefault();
            props.onAdd();
          }}
        />
        <button
          type="button"
          class="btn"
          disabled={props.newRoot.trim() === ""}
          onClick={() => props.onAdd()}
        >
          Add
        </button>
      </BrowsablePath>
      <FieldError id={props.errorId} message={props.error} />
      <p class={hint}>
        Folders searched for local clones of the repos the home repo declares, matched by their git
        URL.
      </p>
    </fieldset>
  );
}

/** A whole number with its label and hint; empty for the server's default. */
function NumberField(props: {
  id: string;
  errorId: string;
  label: string;
  hint: string;
  value: string;
  error: string | undefined;
  onInput: (value: string) => void;
}) {
  const hintId = (): string => `${props.errorId}-hint`;
  return (
    <div class="flex flex-col gap-1.5">
      <label for={props.id} class="text-sm font-medium">
        {props.label}
      </label>
      <input
        id={props.id}
        type="number"
        inputmode="numeric"
        class="field h-11 w-32 px-3"
        placeholder="Default"
        value={props.value}
        aria-invalid={invalidIf(props.error)}
        aria-describedby={describedIf(props.error, `${props.errorId} ${hintId()}`) ?? hintId()}
        onInput={(event) => props.onInput(event.currentTarget.value)}
      />
      <FieldError id={props.errorId} message={props.error} />
      <p id={hintId()} class={hint}>
        {props.hint}
      </p>
    </div>
  );
}

/** Save, with the refusal about no field before it, or the word that it went through. */
function SaveRow(props: { error: string | undefined; saved: boolean; busy: boolean }) {
  return (
    <div class="flex flex-wrap items-center justify-end gap-3">
      <Show when={props.error}>
        {(message) => (
          <p role="alert" class={["min-w-0 flex-1 basis-48", fieldError]}>
            {message()}
          </p>
        )}
      </Show>
      <Show when={props.saved}>
        <p role="status" class="min-w-0 flex-1 text-sm text-tone-success">
          Saved.
        </p>
      </Show>
      <button type="submit" class="btn btn-primary" disabled={props.busy}>
        {props.busy ? "Saving…" : "Save"}
      </button>
    </div>
  );
}

/**
 * The three settings, edited as a draft of what the server stores. A refusal
 * is shown at the field it is about (see `blameSettingsField`), or by the
 * Save button when it is about none.
 */
/** The runner, the model per runner and the permissions a session starts on when it names none. */
function RunnerDefaults(props: {
  runners: readonly RunnerInfo[];
  runner: string;
  models: Readonly<Record<string, string>>;
  permissionMode: PermissionMode | undefined;
  onRunner: (runner: string) => void;
  onModel: (runner: string, model: string) => void;
  onPermissionMode: (mode: PermissionMode) => void;
}) {
  const runnerId = createUniqueId();
  return (
    <fieldset class="flex flex-col gap-3">
      <legend class="mb-1.5 text-sm font-medium">Defaults for new sessions</legend>
      <div class="flex flex-col gap-1.5">
        <label for={runnerId} class="text-sm font-medium">
          Default runner
        </label>
        <select
          id={runnerId}
          class="field h-11 px-2 font-mono sm:max-w-xs"
          onChange={(event) => props.onRunner(event.currentTarget.value)}
        >
          <option value="" selected={props.runner === ""}>
            server default
          </option>
          <For each={props.runners}>
            {(info) => (
              <option value={info.id} selected={info.id === props.runner}>
                {info.id}
              </option>
            )}
          </For>
        </select>
      </div>
      <For each={props.runners.filter((info) => info.models.length > 0)}>
        {(info) => (
          <ModelField
            class="sm:max-w-xs"
            label={`Default model for ${info.id}`}
            defaultLabel="the CLI's default"
            model={props.models[info.id] ?? ""}
            models={info.models}
            onModel={(model) => props.onModel(info.id, model)}
          />
        )}
      </For>
      <PermissionField
        legend="Default permissions"
        modes={permissionModes}
        value={props.permissionMode}
        onChange={(mode) => props.onPermissionMode(mode)}
      />
      <p class={hint}>
        What the new-session form starts on, and what a session started any other way (an
        automation, a pull request or impact session, the API) runs with when it names no runner,
        model or permissions. The lists are what each runner's CLI offers.
      </p>
    </fieldset>
  );
}

function SettingsForm(props: {
  stored: Settings;
  runners: readonly RunnerInfo[];
  onSave: (next: Settings) => Promise<Settings>;
  /** Reads the server's folders for Browse… */
  listFolders: ListFolders;
}) {
  // Drafts follow the stored value: a save, or a reload, starts them over from what the server has.
  const [homeRepo, setHomeRepo] = createSignal(() => props.stored.home_repo ?? "");
  const [scanRoots, setScanRoots] = createSignal<readonly string[]>(() => props.stored.scan_roots);
  const [cloneRoot, setCloneRoot] = createSignal(() => props.stored.clone_root ?? "");
  const [maxParallel, setMaxParallel] = createSignal(() => typedNumber(props.stored.max_parallel));
  const [refresh, setRefresh] = createSignal(() =>
    typedNumber(props.stored.github_refresh_minutes),
  );
  const [defaultRunner, setDefaultRunner] = createSignal(() => props.stored.default_runner ?? "");
  const [defaultModels, setDefaultModels] = createSignal<Readonly<Record<string, string>>>(
    () => props.stored.default_models,
  );
  const [defaultMode, setDefaultMode] = createSignal(() => props.stored.default_permission_mode);
  const [project, setProject] = createSignal(() => props.stored.github_project ?? "");
  const [autoMove, setAutoMove] = createSignal(() => props.stored.project_auto_move ?? false);
  const [fallback, setFallback] = createSignal(() => props.stored.fallback);
  const [newRoot, setNewRoot] = createSignal("");
  const [busy, setBusy] = createSignal(false);
  const [saved, setSaved] = createSignal(false);
  const [failure, setFailure] = createSignal<Failure>();
  const homeId = createUniqueId();
  const rootId = createUniqueId();
  const cloneId = createUniqueId();
  const parallelId = createUniqueId();
  const refreshId = createUniqueId();
  const projectId = createUniqueId();
  const errorId = createUniqueId();

  const errorOf = (field: SettingsBlame["field"] | undefined): string | undefined =>
    errorAt(failure(), field);

  function edited(): void {
    setSaved(false);
  }

  function addRoot(): void {
    const path = newRoot().trim();
    if (path === "") return;
    setScanRoots(withRoot(scanRoots(), path));
    setNewRoot("");
    edited();
  }

  async function save(): Promise<void> {
    if (busy()) return;
    // A path typed but not added yet is meant to be saved too.
    const next = settingsFromForm({
      homeRepo: homeRepo(),
      scanRoots: [...scanRoots(), newRoot()],
      cloneRoot: cloneRoot(),
      maxParallel: maxParallel(),
      defaultRunner: defaultRunner(),
      defaultModels: defaultModels(),
      defaultPermissionMode: defaultMode(),
      githubRefresh: refresh(),
      githubProject: project(),
      projectAutoMove: autoMove(),
      fallback: fallback(),
    });
    setBusy(true);
    setFailure(undefined);
    setSaved(false);
    try {
      await props.onSave(next);
      setNewRoot("");
      setSaved(true);
    } catch (error) {
      setFailure(failureOf(error, next));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form
      aria-label="Settings"
      // The server says what it accepts (api.rs); the browser's own checks would hide its words.
      novalidate
      class="flex flex-col gap-5"
      onSubmit={onFormSubmit(save)}
    >
      <PathField
        id={homeId}
        errorId={`${errorId}-home`}
        label="Home repo"
        placeholder="/home/you/code/home"
        value={homeRepo()}
        error={errorOf("home_repo")}
        browse={{ list: props.listFolders, pickerLabel: "Choose the home repo" }}
        onInput={(value) => {
          setHomeRepo(value);
          edited();
        }}
      >
        Path, on the server, of the git repo every session is launched from. Empty for none.
      </PathField>

      <ScanRoots
        roots={scanRoots()}
        blamed={blamedRoot(failure())}
        newRoot={newRoot()}
        error={errorOf("scan_roots")}
        inputId={rootId}
        errorId={`${errorId}-scan`}
        onNewRoot={(value) => {
          setNewRoot(value);
          edited();
        }}
        onAdd={addRoot}
        list={props.listFolders}
        onPick={(root) => {
          setScanRoots(withRoot(scanRoots(), root));
          edited();
        }}
        onRemove={(root) => {
          setScanRoots(scanRoots().filter((one) => one !== root));
          edited();
        }}
      />

      <PathField
        id={cloneId}
        errorId={`${errorId}-clone`}
        label="Clone root"
        placeholder="Server default: <data dir>/repos"
        value={cloneRoot()}
        error={errorOf("clone_root")}
        browse={{ list: props.listFolders, pickerLabel: "Choose the clone root" }}
        onInput={(value) => {
          setCloneRoot(value);
          edited();
        }}
      >
        Where a declared repo with no local clone is cloned to. Empty for the server's default.
      </PathField>

      <NumberField
        id={parallelId}
        errorId={`${errorId}-parallel`}
        label="Sessions running at once"
        hint="How many sessions may prepare or run at the same time; the others wait, queued, for a free slot. Child sessions do not count. Empty for the server's default."
        value={maxParallel()}
        error={errorOf("max_parallel")}
        onInput={(value) => {
          setMaxParallel(value);
          edited();
        }}
      />

      <RunnerDefaults
        runners={props.runners}
        runner={defaultRunner()}
        models={defaultModels()}
        permissionMode={defaultMode()}
        onPermissionMode={(mode) => {
          setDefaultMode(mode);
          edited();
        }}
        onRunner={(runner) => {
          setDefaultRunner(runner);
          edited();
        }}
        onModel={(runner, model) => {
          setDefaultModels({ ...defaultModels(), [runner]: model });
          edited();
        }}
      />

      <PathField
        id={projectId}
        errorId={`${errorId}-project`}
        label="GitHub project (optional)"
        placeholder="owner/number or the project's URL"
        value={project()}
        error={errorOf("github_project")}
        onInput={(value) => {
          setProject(value);
          edited();
        }}
      >
        One project for the home repo: a Project tab on the Work page shows its items by status.
        Empty for none. Reading it needs the token's project scope.
      </PathField>
      <label class="flex min-h-11 items-center gap-2 text-sm">
        <input
          type="checkbox"
          checked={autoMove()}
          onChange={(event) => {
            setAutoMove(event.currentTarget.checked);
            edited();
          }}
        />
        Move project items when a session's pull request opens or merges
      </label>

      <NumberField
        id={refreshId}
        errorId={`${errorId}-refresh`}
        label="GitHub refresh, in minutes"
        hint="How often pull requests and CI runs are read again from GitHub for linked sessions and the Work page, outside shipping. 0 turns it off. Empty for the server's default (5)."
        value={refresh()}
        error={errorOf("github_refresh_minutes")}
        onInput={(value) => {
          setRefresh(value);
          edited();
        }}
      />

      <FallbackSettings
        runners={props.runners}
        value={fallback()}
        onChange={(next) => {
          setFallback(next);
          edited();
        }}
      />

      <SaveRow error={errorOf(undefined)} saved={saved()} busy={busy()} />
    </form>
  );
}

/** What the home repo declares, as the repo list and the sets report it. Read-only. */
function HomeRepoSummary(props: {
  homeRepo: string;
  registry: RepoRegistry;
  sets: readonly RepoSet[];
  onRescan: () => Promise<void>;
  onRetry: () => void;
}) {
  const rescan = createRequest(() => props.onRescan());
  const repos = () => (props.registry.status === "ready" ? props.registry.repos : undefined);
  const loadError = () => (props.registry.status === "error" ? props.registry : undefined);
  const totals = createMemo(() => {
    const declared = (repos() ?? []).filter((repo) => repo.declared);
    const found = declared.filter((repo) => repo.available).length;
    return { declared: declared.length, found, missing: declared.length - found };
  });
  const problem = (): string | null => repos()?.find((repo) => repo.home)?.problem ?? null;

  return (
    <>
      <div class="flex items-center justify-between gap-2">
        <p class="min-w-0 truncate font-mono text-sm text-muted" title={props.homeRepo}>
          {props.homeRepo}
        </p>
        <button
          type="button"
          class="btn shrink-0"
          title="Read the home repo's list again and look for clones under the scan roots"
          disabled={rescan.busy()}
          onClick={() => void rescan.run()}
        >
          {rescan.busy() ? "Rescanning…" : "Rescan"}
        </button>
      </div>
      <Show when={rescan.error()}>
        {(message) => (
          <p role="alert" class={fieldError}>
            Could not rescan: {message()}
          </p>
        )}
      </Show>
      <Switch>
        <Match when={props.registry.status === "loading"}>
          <p class="text-sm text-muted">Reading the repo list…</p>
        </Match>
        <Match when={loadError()}>
          {(failure) => (
            <LoadFailure
              what="The repo list"
              message={failure().message}
              onRetry={() => props.onRetry()}
            />
          )}
        </Match>
        <Match when={true}>
          <Show when={problem()}>
            {(message) => (
              <p
                role="alert"
                class="rounded-md border border-tone-danger bg-danger-soft px-3 py-2 text-sm wrap-break-word"
              >
                {message()}
              </p>
            )}
          </Show>
          <dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 text-sm">
            <dt class="text-muted">Declared</dt>
            <dd>{counted(totals().declared, "repo", "repos")}</dd>
            <dt class="text-muted">Found locally</dt>
            <dd>{totals().found}</dd>
            <dt class="text-muted">Not cloned</dt>
            <dd class={{ "text-tone-attention": totals().missing > 0 }}>{totals().missing}</dd>
            <dt class="text-muted">Sets</dt>
            <dd>
              <Show when={props.sets.length > 0} fallback="none">
                <ul class="flex flex-col gap-0.5">
                  <For each={props.sets} keyed={(set) => set.name}>
                    {(set) => (
                      <li>
                        <span class="font-medium">{set().name}</span>{" "}
                        <span class="text-muted">
                          ({counted(set().repo_ids.length, "repo", "repos")})
                        </span>
                      </li>
                    )}
                  </For>
                </ul>
              </Show>
            </dd>
          </dl>
        </Match>
      </Switch>
    </>
  );
}

/** Every workflow the home repo offers, and what is wrong with those that cannot be used. */
function WorkflowList(props: { catalog: WorkflowCatalog; onRetry: () => void }) {
  return (
    <Switch>
      <Match when={props.catalog.status === "loading"}>
        <p class="text-sm text-muted">Reading the workflows…</p>
      </Match>
      <Match when={props.catalog.status === "error" ? props.catalog : undefined}>
        {(failure) => (
          <LoadFailure
            what="The workflows"
            message={failure().message}
            onRetry={() => props.onRetry()}
          />
        )}
      </Match>
      <Match when={props.catalog.status === "ready" ? props.catalog.workflows : undefined}>
        {(workflows) => (
          <>
            <ul aria-label="Workflows" class="divide-y divide-line rounded-md border border-line">
              <For each={workflows()} keyed={(one) => one.id}>
                {(one) => (
                  <li
                    data-workflow={one().id}
                    data-invalid={one().problem === null ? undefined : ""}
                    class="flex flex-col gap-1 px-3 py-2"
                  >
                    <div class="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5">
                      <span class="font-medium wrap-anywhere">{one().name}</span>
                      <span class="font-mono text-xs text-muted wrap-anywhere">{one().id}</span>
                      <span class="ml-auto text-xs text-muted">
                        <Show
                          when={one().graph}
                          fallback={<span class="font-medium text-tone-danger">Has errors</span>}
                        >
                          {(graph) => <span>{counted(stepCount(graph()), "step", "steps")}</span>}
                        </Show>
                      </span>
                    </div>
                    <Show
                      when={!one().builtin}
                      fallback={<p class="text-xs text-muted">Built in</p>}
                    >
                      <div class="flex flex-wrap gap-2">
                        <a href={`/workflows/${encodeURIComponent(one().id)}`} class="btn">
                          Edit
                        </a>
                        <a href={`/workflows/new?from=${encodeURIComponent(one().id)}`} class="btn">
                          Copy
                        </a>
                      </div>
                    </Show>
                    <Show when={one().problem !== null}>
                      <ul
                        aria-label={`Problems in ${one().id}`}
                        class="overflow-x-auto rounded bg-danger-soft px-2 py-1.5 font-mono text-xs"
                      >
                        <For each={problemLines(one())}>
                          {(line) => <li class="whitespace-pre-wrap wrap-anywhere">{line}</li>}
                        </For>
                      </ul>
                    </Show>
                  </li>
                )}
              </For>
            </ul>
            <a href="/workflows/new" class="btn self-start">
              New workflow
            </a>
            <p class={hint}>
              Workflows are the <span class="font-mono">.yaml</span> files in the home repo's{" "}
              <span class="font-mono">.calin/workflows</span> folder; the file name is the id.
            </p>
          </>
        )}
      </Match>
    </Switch>
  );
}

function HomeRepoExplained() {
  return (
    <>
      <p class="text-sm">
        A home repo is the git repo you start every session from. It lists your other repos by name
        in <span class="font-mono">.calin/repos.yaml</span>, optionally grouped into sets, so a
        session can attach the ones its task touches. Set one up below, or type the path of one you
        have above; a minimal list looks like this:
      </p>
      <pre
        tabindex="0"
        aria-label="Example repos.yaml"
        class="overflow-x-auto rounded-md bg-sunken p-3 font-mono text-xs"
      >
        {EXAMPLE}
      </pre>
    </>
  );
}

/** `/settings`: where this machine keeps its repos, and what the home repo declares. */
/** Light, dark or the system's setting; kept in this browser, applied at once. */
function AppearanceSettings() {
  const theme = themeState();
  const group = createUniqueId();
  return (
    <fieldset class="flex flex-col gap-2">
      <legend class="mb-1.5 text-sm font-medium">Theme</legend>
      <div class="flex flex-wrap gap-2">
        <For each={themeChoices}>
          {(one) => (
            <label class="choice items-center gap-2">
              <input
                type="radio"
                name={group}
                value={one.choice}
                class="size-5 accent-accent"
                checked={theme.choice() === one.choice}
                onChange={() => theme.setChoice(one.choice)}
              />
              {one.label}
            </label>
          )}
        </For>
      </div>
      <p class={hint}>System follows this device's light or dark setting.</p>
    </fieldset>
  );
}

export default function SettingsPage() {
  const app = useContext(AppContext);
  const summaryId = createUniqueId();
  const workflowsId = createUniqueId();

  onSettled(() => {
    app.loadSettings();
    app.loadRepos();
    app.loadWorkflows();
    app.loadRunners();
  });

  const stored = () => settingsOf(app.settings());
  const failed = () => {
    const state = app.settings();
    return state.status === "error" ? state : undefined;
  };

  return (
    <section class="min-h-0 flex-1 overflow-y-auto overscroll-contain">
      <div class="mx-auto flex w-full max-w-2xl flex-col gap-5 px-3 py-3 lg:px-4 lg:py-8">
        <header class="flex items-center gap-2">
          <a href="/" aria-label="Back to sessions" class="btn btn-ghost px-0 lg:hidden">
            <span aria-hidden="true">←</span>
          </a>
          <h1 class="text-xl font-semibold">Settings</h1>
        </header>
        <AppearanceSettings />
        <Switch>
          <Match when={failed()}>
            {(failure) => (
              <div role="alert" class="flex flex-col items-start gap-2 text-sm">
                <p>The settings could not be loaded: {failure().message}</p>
                <button type="button" class="btn" onClick={() => app.loadSettings()}>
                  Try again
                </button>
              </div>
            )}
          </Match>
          <Match when={stored()}>
            {(settings) => (
              <>
                <SettingsForm
                  stored={settings()}
                  runners={catalogRunners(app.runnerCatalog())}
                  onSave={(next) => app.saveSettings(next)}
                  listFolders={app.home.listFolders}
                />
                <section
                  id={HOME_SETUP_ANCHOR}
                  aria-labelledby={summaryId}
                  class="flex scroll-mt-4 flex-col gap-3 border-t border-line pt-4"
                >
                  <h2 id={summaryId} class="text-sm font-medium">
                    Home repo catalog
                  </h2>
                  <Show
                    when={settings().home_repo}
                    fallback={
                      <>
                        <HomeRepoExplained />
                        <HomeSetupFlow home={app.home} />
                        <div class="flex flex-col gap-1 border-t border-line pt-3">
                          <h3 class="text-sm font-medium">Add repos from a folder</h3>
                          <p class="text-sm text-muted">
                            Set up a home repo first: the repos found are added to its list.
                          </p>
                        </div>
                      </>
                    }
                  >
                    {(homeRepo) => (
                      <>
                        <HomeRepoSummary
                          homeRepo={homeRepo()}
                          registry={app.repos()}
                          sets={app.repoSets()}
                          onRescan={() => app.rescanRepos()}
                          onRetry={() => app.loadRepos()}
                        />
                        <div class="border-t border-line pt-3">
                          <AddReposFlow home={app.home} homeRepo={homeRepo()} />
                        </div>
                      </>
                    )}
                  </Show>
                </section>
                <section
                  aria-labelledby={workflowsId}
                  class="flex flex-col gap-3 border-t border-line pt-4"
                >
                  <h2 id={workflowsId} class="text-sm font-medium">
                    Workflows
                  </h2>
                  <WorkflowList catalog={app.workflows()} onRetry={() => app.loadWorkflows()} />
                </section>
              </>
            )}
          </Match>
          <Match when={true}>
            <p class="text-sm text-muted">Loading settings…</p>
          </Match>
        </Switch>
        <section aria-label="Disk" class="flex flex-col gap-2 border-t border-line pt-4 text-sm">
          <h2 class="font-medium">Worktrees</h2>
          <p class="text-muted">
            See every session's worktree with its size, unsaved work and pull requests, and delete
            the ones you no longer need.
          </p>
          <a href="/worktrees" class="btn self-start">
            Manage worktrees
          </a>
        </section>
        <BrowserPairing />
        <KeyboardSettings />
        <InstallHint />
        <NotificationSettings />
        {/* Local mode has nobody to sign in, and these routes answer 409 there (api.rs). */}
        <Show when={app.auth().status === "signed_in"}>
          <AccessSettings />
        </Show>
      </div>
    </section>
  );
}
