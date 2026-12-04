import type { JSX } from "@solidjs/web";
import { createSignal, createUniqueId, For, onSettled, Show } from "solid-js";
import type { FolderScan } from "@calin/client/gen/FolderScan";
import type { HomeSetupPlan } from "@calin/client/gen/HomeSetupPlan";
import type { HomeStatus } from "@calin/client/gen/HomeStatus";
import { counted } from "../lib/format";
import { createRequest } from "../lib/request";
import type { HomeCalls } from "../state/app";
import { BrowsablePath } from "./FolderPicker";

const hint = "text-xs text-muted";
const REPOS_FILE = ".calin/repos.yaml";

/** Where the home page's call to action lands (workspace spec, section 6). */
export const HOME_SETUP_ANCHOR = "home-repo";

/** A path field with Browse…, which opens the folder picker under it. */
function FolderField(props: {
  label: string;
  value: string;
  placeholder: string;
  pickerLabel: string;
  selectLabel: string;
  list: HomeCalls["listFolders"];
  onInput: (path: string) => void;
  /** A folder chosen in the picker; `onInput` when absent. */
  onPick?: (path: string) => void;
  fieldRef?: (field: HTMLInputElement) => void;
  children?: JSX.Element;
}) {
  const id = createUniqueId();
  return (
    <div class="flex flex-col gap-1.5">
      <label for={id} class="text-sm font-medium">
        {props.label}
      </label>
      <BrowsablePath
        value={props.value}
        list={props.list}
        pickerLabel={props.pickerLabel}
        selectLabel={props.selectLabel}
        onPick={(path) => (props.onPick ?? props.onInput)(path)}
      >
        <input
          id={id}
          ref={(field) => props.fieldRef?.(field)}
          type="text"
          class="field h-11 min-w-0 flex-1 px-3 font-mono"
          placeholder={props.placeholder}
          autocomplete="off"
          autocapitalize="off"
          spellcheck={false}
          value={props.value}
          onInput={(event) => props.onInput(event.currentTarget.value)}
        />
      </BrowsablePath>
      <Show when={props.children}>
        <p class={hint}>{props.children}</p>
      </Show>
    </div>
  );
}

/** A list of paths in the home repo, in mono, under a heading of its own. */
function PathList(props: { title: string; paths: readonly string[] }) {
  return (
    <Show when={props.paths.length > 0}>
      <div class="flex flex-col gap-1">
        <p class="text-sm">{props.title}</p>
        <ul class="flex flex-col gap-0.5 rounded bg-sunken px-3 py-2 font-mono text-xs">
          <For each={props.paths}>{(path) => <li class="wrap-anywhere">{path}</li>}</For>
        </ul>
      </div>
    </Show>
  );
}

/** What setting up would do, said before anything is written. */
function PlanView(props: { plan: HomeSetupPlan }) {
  return (
    <div data-part="home-plan" class="flex flex-col gap-2 rounded-md border border-line p-3">
      <p class="text-sm">
        In <span class="font-mono wrap-anywhere">{props.plan.path}</span>, Calin will:
      </p>
      <ul class="ml-4 list-disc text-sm">
        <Show when={!props.plan.exists}>
          <li>create the folder;</li>
        </Show>
        <Show
          when={props.plan.git_init}
          fallback={<li>use the git repo that is there, history and files as they are;</li>}
        >
          <li>
            run <span class="font-mono">git init</span>;
          </li>
        </Show>
        <li>write {counted(props.plan.create.length, "file", "files")}, listed below.</li>
      </ul>
      <PathList title="Created:" paths={props.plan.create} />
      <PathList title="Already there, kept as they are:" paths={props.plan.keep} />
      <p class={hint}>
        Nothing is overwritten and nothing is committed: the files are yours to review and commit.
      </p>
    </div>
  );
}

/**
 * Sets up a home repo the way `calin home init <folder>` does, then makes it
 * the home repo: pick or type a folder, see what will be written, confirm.
 */
export function HomeSetupFlow(props: { home: HomeCalls }) {
  const [path, setPath] = createSignal("");
  const [plan, setPlan] = createSignal<HomeSetupPlan>();
  const preview = createRequest(async () => {
    setPlan(await props.home.previewHome(path().trim()));
  });
  const setUp = createRequest(async () => {
    const shown = plan();
    if (shown) await props.home.setUp(shown.path);
  });
  let field: HTMLInputElement | undefined;

  onSettled(() => {
    // Arriving from the home page's call to action: the first thing to do is here.
    if (location.hash === `#${HOME_SETUP_ANCHOR}`) field?.focus();
  });

  return (
    <div data-part="home-setup" class="flex flex-col gap-3">
      <h3 class="text-sm font-medium">Set up a home repo</h3>
      <FolderField
        label="Folder"
        value={path()}
        placeholder="/home/you/code/home"
        pickerLabel="Choose the home repo's folder"
        selectLabel="Use this folder"
        list={props.home.listFolders}
        fieldRef={(element) => (field = element)}
        onInput={(next) => {
          setPath(next);
          setPlan(undefined);
          preview.clearError();
          setUp.clearError();
        }}
      >
        An empty folder, a new one (it is created) or a git repo you already have. Its full path on
        the server.
      </FolderField>
      <Show when={!plan()}>
        <button
          type="button"
          class="btn self-start"
          disabled={path().trim() === "" || preview.busy()}
          onClick={() => void preview.run()}
        >
          {preview.busy() ? "Reading the folder…" : "Show what will be written"}
        </button>
      </Show>
      <Show when={preview.error()}>
        {(message) => (
          <p role="alert" class="text-sm wrap-break-word text-tone-danger">
            {message()}
          </p>
        )}
      </Show>
      <Show when={plan()}>
        {(shown) => (
          <>
            <PlanView plan={shown()} />
            <div class="flex flex-wrap gap-2">
              <button
                type="button"
                class="btn"
                disabled={setUp.busy()}
                onClick={() => void setUp.run()}
              >
                {setUp.busy() ? "Setting up…" : "Set up the home repo here"}
              </button>
              <button type="button" class="btn btn-ghost" onClick={() => setPlan(undefined)}>
                Change folder
              </button>
            </div>
            <Show when={setUp.error()}>
              {(message) => (
                <p role="alert" class="text-sm wrap-break-word text-tone-danger">
                  {message()}
                </p>
              )}
            </Show>
          </>
        )}
      </Show>
    </div>
  );
}

/** Whether `.calin/repos.yaml` waits for a commit, and the explicit Commit. */
function CommitRow(props: {
  status: HomeStatus;
  home: HomeCalls;
  onStatus: (status: HomeStatus) => void;
}) {
  const commit = createRequest(async () =>
    props.onStatus((await props.home.commitHomeRepos()).status),
  );
  return (
    <Show when={props.status.repos_file_uncommitted}>
      <div
        role="status"
        data-part="home-uncommitted"
        class="flex flex-wrap items-center gap-2 rounded-md bg-sunken px-3 py-2 text-sm"
      >
        <p class="min-w-0 flex-1 basis-56">
          The home repo has uncommitted changes in <span class="font-mono">{REPOS_FILE}</span>.
          Commit them when the list looks right.
        </p>
        <button
          type="button"
          class="btn"
          title="Commits that file alone, as chore(home): add repos"
          disabled={commit.busy()}
          onClick={() => void commit.run()}
        >
          {commit.busy() ? "Committing…" : "Commit"}
        </button>
        <Show when={commit.error()}>
          {(message) => (
            <p role="alert" class="basis-full text-sm wrap-break-word text-tone-danger">
              {message()}
            </p>
          )}
        </Show>
      </div>
    </Show>
  );
}

/** One clone the scan found, ticked unless the home repo declares it already. */
function FoundRow(props: {
  name: string;
  url: string | null;
  declared: boolean;
  ticked: boolean;
  onTick: (ticked: boolean) => void;
}) {
  return (
    <li>
      <label
        class={[
          "flex min-h-11 items-start gap-3 px-3 py-2",
          props.declared ? "text-muted" : "cursor-pointer hover:bg-sunken",
        ]}
      >
        <input
          type="checkbox"
          class="mt-0.5 size-5 shrink-0 accent-accent"
          checked={props.ticked}
          disabled={props.declared}
          onChange={(event) => props.onTick(event.currentTarget.checked)}
        />
        <span class="flex min-w-0 flex-1 flex-col">
          <span class="flex flex-wrap items-baseline gap-x-2">
            <span class="font-medium">{props.name}</span>
            <Show when={props.declared}>
              <span class="text-xs">already in the list</span>
            </Show>
          </span>
          <Show
            when={props.url}
            fallback={
              <span class="text-xs text-muted">No origin remote: found by its folder name</span>
            }
          >
            {(url) => <span class="font-mono text-xs wrap-anywhere text-muted">{url()}</span>}
          </Show>
        </span>
      </label>
    </li>
  );
}

/** The scan's clones as a checklist, and the Add button. */
function ScanResult(props: {
  scan: FolderScan;
  ticked: ReadonlySet<string>;
  busy: boolean;
  onTick: (path: string, ticked: boolean) => void;
  onAdd: () => void;
}) {
  const addable = () => props.scan.repos.filter((repo) => !repo.declared);
  return (
    <div data-part="scan-result" class="flex flex-col gap-2">
      <Show
        when={props.scan.repos.length > 0}
        fallback={
          <p class="text-sm text-muted">
            No git repo directly in <span class="font-mono">{props.scan.path}</span>.
          </p>
        }
      >
        <p class="text-sm">
          {counted(props.scan.repos.length, "git repo", "git repos")} in{" "}
          <span class="font-mono wrap-anywhere">{props.scan.path}</span>
        </p>
        <ul aria-label="Repos found" class="divide-y divide-line rounded-md border border-line">
          <For each={props.scan.repos}>
            {(repo) => (
              <FoundRow
                name={repo.name}
                url={repo.url}
                declared={repo.declared}
                ticked={!repo.declared && props.ticked.has(repo.path)}
                onTick={(ticked) => props.onTick(repo.path, ticked)}
              />
            )}
          </For>
        </ul>
      </Show>
      <Show when={props.scan.notes.length > 0}>
        <ul class={["flex flex-col gap-0.5", hint]}>
          <For each={props.scan.notes}>{(note) => <li class="wrap-anywhere">{note}</li>}</For>
        </ul>
      </Show>
      <Show when={addable().length > 0}>
        <div class="flex flex-wrap items-center gap-2">
          <button
            type="button"
            class="btn"
            disabled={props.ticked.size === 0 || props.busy}
            onClick={() => props.onAdd()}
          >
            {props.busy
              ? "Adding…"
              : `Add ${counted(props.ticked.size, "repo", "repos")} to the home repo`}
          </button>
          <p class={hint}>
            Added to <span class="font-mono">{REPOS_FILE}</span>, and the folder to the scan roots.
            Nothing is committed.
          </p>
        </div>
      </Show>
    </div>
  );
}

/**
 * Adds the git repos found in one folder to the home repo's list, and the
 * folder to the scan roots; commits only on an explicit Commit.
 */
export function AddReposFlow(props: { home: HomeCalls; homeRepo: string }) {
  const [folder, setFolder] = createSignal("");
  const [scan, setScan] = createSignal<FolderScan>();
  const [ticked, setTicked] = createSignal<ReadonlySet<string>>(new Set());
  const [added, setAdded] = createSignal<readonly string[]>();
  const [status, setStatus] = createSignal<HomeStatus>();
  // The folder is an argument: a signal written in the same tick still reads its old value.
  const scanning = createRequest(async (path: string) => {
    const found = await props.home.scanFolder(path.trim());
    setScan(found);
    setTicked(new Set(found.repos.filter((repo) => !repo.declared).map((repo) => repo.path)));
    setAdded(undefined);
  });
  const adding = createRequest(async () => {
    const shown = scan();
    if (!shown) return;
    const done = await props.home.addRepos({ folder: shown.path, paths: [...ticked()] });
    setAdded(done.added);
    setStatus(done.status);
    setScan(undefined);
  });

  onSettled(() => {
    props.home.homeStatus().then(setStatus, () => undefined);
  });

  function tick(path: string, on: boolean): void {
    const next = new Set(ticked());
    if (on) next.add(path);
    else next.delete(path);
    setTicked(next);
  }

  return (
    <div data-part="add-repos" class="flex flex-col gap-3">
      <h3 class="text-sm font-medium">Add repos from a folder</h3>
      <FolderField
        label="Folder to scan"
        value={folder()}
        placeholder="/home/you/code"
        pickerLabel="Choose the folder to scan"
        selectLabel="Scan this folder"
        list={props.home.listFolders}
        onInput={(next) => {
          setFolder(next);
          setScan(undefined);
          scanning.clearError();
        }}
        onPick={(next) => {
          setFolder(next);
          // "Scan this folder" in the picker: no second click.
          void scanning.run(next);
        }}
      >
        The git repos directly inside it are listed; a session's worktrees and hidden folders are
        skipped.
      </FolderField>
      <Show when={!scan()}>
        <button
          type="button"
          class="btn self-start"
          disabled={folder().trim() === "" || scanning.busy()}
          onClick={() => void scanning.run(folder())}
        >
          {scanning.busy() ? "Scanning…" : "Scan"}
        </button>
      </Show>
      <Show when={scanning.error() ?? adding.error()}>
        {(message) => (
          <p role="alert" class="text-sm wrap-break-word text-tone-danger">
            {message()}
          </p>
        )}
      </Show>
      <Show when={scan()}>
        {(shown) => (
          <ScanResult
            scan={shown()}
            ticked={ticked()}
            busy={adding.busy()}
            onTick={tick}
            onAdd={() => void adding.run()}
          />
        )}
      </Show>
      <Show when={added()}>
        {(names) => (
          <p role="status" class="text-sm text-tone-success">
            {names().length === 0
              ? "Nothing was added: every repo picked is in the list already."
              : `Added ${names().join(", ")} to ${REPOS_FILE}.`}
          </p>
        )}
      </Show>
      <Show when={status()}>
        {(shown) => <CommitRow status={shown()} home={props.home} onStatus={setStatus} />}
      </Show>
    </div>
  );
}
