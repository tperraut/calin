import type { FolderScan } from "@calin/client/gen/FolderScan";
import type { HomeStatus } from "@calin/client/gen/HomeStatus";
import { createSignal, For, Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { Button } from "../../ui/Button";
import { Failure } from "../../ui/Failure";
import { FolderBrowser } from "./FolderBrowser";
import type { HomeStatusState } from "./homeStatus";
import type { Machine } from "./machine";

const REPOS_FILE = ".calin/repos.yaml";

/** One clone the scan found, ticked unless the home repo declares it already. */
function Found(props: {
  repo: FolderScan["repos"][number];
  ticked: boolean;
  onTick: (ticked: boolean) => void;
}) {
  return (
    <li class="border-t border-line first:border-t-0">
      <label
        class={[
          "flex min-h-11 items-start gap-3 px-3 py-2 desk:min-h-0",
          props.repo.declared ? "text-muted" : "cursor-pointer hover:bg-selected",
        ]}
      >
        <span class="flex h-5 flex-none items-center">
          <input
            type="checkbox"
            class="size-5 accent-accent desk:size-4"
            checked={props.ticked}
            disabled={props.repo.declared}
            onChange={(event) => props.onTick(event.currentTarget.checked)}
          />
        </span>
        <span class="flex min-w-0 flex-1 flex-col">
          <span class="flex flex-wrap items-baseline gap-x-2">
            <span class="font-medium">{props.repo.name}</span>
            <Show when={props.repo.declared}>
              <span class="text-small">already in the list</span>
            </Show>
          </span>
          <span class="break-all text-small text-muted">
            {props.repo.url ?? "No origin remote: found by its folder name"}
          </span>
        </span>
      </label>
    </li>
  );
}

/**
 * Step 2: the repos Calin works in. Calin lists the git repos directly inside a folder; the user
 * ticks the ones to add. They go into the home repo's `.calin/repos.yaml` and the folder into
 * the scan roots; nothing is committed until the user asks. Needs a home repo and the paired
 * browser. `home` is the file's status, which other writers on the screen share.
 */
export function AddReposStep(props: { machine: Machine; home: HomeStatusState }) {
  const { api } = useContext(AppDataContext);
  const [browsing, setBrowsing] = createSignal(false);
  const [scan, setScan] = createSignal<FolderScan | undefined>();
  const [ticked, setTicked] = createSignal<ReadonlySet<string>>(new Set());
  const [busy, setBusy] = createSignal(false);
  const [problem, setProblem] = createSignal<string | undefined>();
  const [added, setAdded] = createSignal<readonly string[] | undefined>();
  const status = () => props.home.status();
  const setStatus = (next: HomeStatus) => props.home.set(next);
  const hasHome = () => props.machine.settings()?.home_repo != null;

  // A folder that is a repo itself is added alone: the scan of its parent finds it, and only it
  // is ticked.
  const scanFolder = async (path: string, git: boolean): Promise<void> => {
    setProblem(undefined);
    try {
      const listing = git ? await api.listFolders(path, false) : undefined;
      const found = await api.scanFolder(listing?.parent ?? path);
      setScan(found);
      setTicked(
        new Set(
          found.repos
            .filter(
              (repo) => !repo.declared && (listing === undefined || repo.path === listing.path),
            )
            .map((repo) => repo.path),
        ),
      );
      setAdded(undefined);
      setBrowsing(false);
    } catch (error) {
      setProblem(messageOf(error));
    }
  };
  const tick = (path: string, on: boolean) =>
    setTicked((known) => {
      const next = new Set(known);
      if (on) next.add(path);
      else next.delete(path);
      return next;
    });
  const add = async (found: FolderScan): Promise<void> => {
    setBusy(true);
    setProblem(undefined);
    try {
      const result = await api.addRepos({ folder: found.path, paths: [...ticked()] });
      setAdded(result.added);
      setStatus(result.status);
      setScan(undefined);
      void props.machine.refresh();
    } catch (error) {
      setProblem(messageOf(error));
    } finally {
      setBusy(false);
    }
  };
  const commit = async (): Promise<void> => {
    setBusy(true);
    setProblem(undefined);
    try {
      setStatus((await api.commitHomeRepos()).status);
    } catch (error) {
      setProblem(messageOf(error));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <Show when={!browsing() && scan() === undefined}>
        <div class="flex flex-wrap items-center gap-2">
          <Button disabled={!hasHome()} onClick={() => setBrowsing(true)}>
            Scan a folder
          </Button>
          <Show when={!hasHome()}>
            <span class="text-muted">after step 1</span>
          </Show>
        </div>
      </Show>
      <Show when={browsing()}>
        <FolderBrowser
          label="Choose the folder to scan"
          useLabel="Scan this folder"
          onPick={(path, git) => void scanFolder(path, git)}
          onCancel={() => setBrowsing(false)}
        />
      </Show>
      <Show when={scan()}>
        {(found) => (
          <div class="flex flex-col gap-2">
            <Show
              when={found().repos.length > 0}
              fallback={
                <span class="text-muted">
                  No git repo directly in{" "}
                  <span class="break-all font-code text-mono">{found().path}</span>.
                </span>
              }
            >
              <span>
                {found().repos.length} git {found().repos.length === 1 ? "repo" : "repos"} in{" "}
                <span class="break-all font-code text-mono">{found().path}</span>
              </span>
              <ul
                aria-label="Repos found"
                class="m-0 list-none overflow-hidden rounded-box border border-line bg-window p-0"
              >
                <For each={found().repos}>
                  {(repo) => (
                    <Found
                      repo={repo}
                      ticked={!repo.declared && ticked().has(repo.path)}
                      onTick={(on) => tick(repo.path, on)}
                    />
                  )}
                </For>
              </ul>
            </Show>
            <For each={found().notes}>
              {(note) => <span class="text-small text-muted">{note}</span>}
            </For>
            <div class="flex flex-wrap items-center gap-2">
              <Button
                variant="primary"
                disabled={ticked().size === 0 || busy()}
                onClick={() => void add(found())}
              >
                {busy()
                  ? "Adding…"
                  : `Add ${ticked().size} ${ticked().size === 1 ? "repo" : "repos"}`}
              </Button>
              <Button onClick={() => setScan(undefined)}>Change folder</Button>
              <span class="text-small text-muted">
                Added to <span class="font-code text-mono">{REPOS_FILE}</span>. Nothing is
                committed.
              </span>
            </div>
          </div>
        )}
      </Show>
      <Failure message={problem()} />
      <Show when={added()}>
        {(names) => (
          <span role="status" class="text-done">
            {names().length === 0
              ? "Nothing was added: every repo picked is in the list already."
              : `Added ${names().join(", ")}.`}
          </span>
        )}
      </Show>
      <Show when={status()?.repos_file_uncommitted === true}>
        <div class="flex flex-wrap items-center gap-2 rounded-box bg-window px-3 py-2">
          <span class="min-w-0 flex-1 basis-56">
            The home repo has uncommitted changes in{" "}
            <span class="font-code text-mono">{REPOS_FILE}</span>. Commit them when the list looks
            right.
          </span>
          <Button disabled={busy()} onClick={() => void commit()}>
            Commit
          </Button>
        </div>
      </Show>
    </>
  );
}
