import type { FolderListing } from "@calin/client/gen/FolderListing";
import { createSignal, For, onSettled, Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { Button } from "../../ui/Button";
import { Chip } from "../../ui/Chip";
import { Failure } from "../../ui/Failure";
import { IconButton } from "../../ui/IconButton";

/** A path inside `folder`, whatever the folder's ending (the server's paths are absolute, with `/`). */
export const inFolder = (folder: string, name: string): string =>
  `${folder.replace(/\/+$/, "")}/${name.trim()}`;

/**
 * Walks the folders of the machine Calin runs on (`GET /folders`, from the user's home) and hands
 * back the one chosen. With `create`, it asks for a name and hands back a folder inside the one
 * shown: the server creates it when it sets up the home repo. Reading folders needs the paired
 * browser; the server's refusal is shown here.
 */
export function FolderBrowser(props: {
  label: string;
  useLabel: string;
  create?: boolean;
  /** `git`: the folder picked is itself a git repo. */
  onPick: (path: string, git: boolean) => void;
  onCancel: () => void;
}) {
  const { api } = useContext(AppDataContext);
  const [listing, setListing] = createSignal<FolderListing | undefined>();
  const [problem, setProblem] = createSignal<string | undefined>();
  const [name, setName] = createSignal("");
  const [typed, setTyped] = createSignal("");
  const open = (path: string | undefined) => {
    setProblem(undefined);
    api.listFolders(path, false).then(setListing, (error: unknown) => setProblem(messageOf(error)));
  };
  onSettled(() => open(undefined));
  const target = (): string | undefined => {
    const here = listing();
    if (here === undefined) return undefined;
    if (props.create !== true) return here.path;
    // One folder name: a path or a dot-dot would reach outside the folder shown.
    const named = name().trim();
    return named === "" || named === ".." || named.includes("/")
      ? undefined
      : inFolder(here.path, named);
  };

  return (
    <div
      role="group"
      aria-label={props.label}
      class="flex flex-col gap-3 rounded-box border border-line bg-window p-3"
    >
      <div class="flex items-center gap-2">
        <IconButton
          icon="back"
          variant="boxed"
          label="Parent folder"
          disabled={listing()?.parent == null}
          onClick={() => open(listing()?.parent ?? undefined)}
        />
        <span class="min-w-0 flex-1 break-all font-code text-mono">{listing()?.path ?? "…"}</span>
        <Show when={listing()?.git}>
          <Chip>git repo</Chip>
        </Show>
      </div>
      <ul
        aria-label="Folders"
        class="m-0 flex max-h-64 list-none flex-col overflow-y-auto rounded-box border border-line bg-card p-0"
      >
        <For
          each={listing()?.folders ?? []}
          fallback={
            <li class="px-3 py-2 text-muted">
              {listing() === undefined ? "Reading…" : "No folder here."}
            </li>
          }
        >
          {(folder) => (
            <li class="border-t border-line first:border-t-0">
              <button
                type="button"
                class="flex min-h-11 w-full items-center gap-2 px-3 py-2 text-left hover:bg-selected desk:min-h-8"
                onClick={() => open(inFolder(listing()?.path ?? "", folder.name))}
              >
                <span class="min-w-0 flex-1 break-all">{folder.name}</span>
                <Show when={folder.git}>
                  <Chip>git repo</Chip>
                </Show>
              </button>
            </li>
          )}
        </For>
      </ul>
      <Show when={listing()?.truncated}>
        <span class="text-small text-muted">More folders than are listed. Type a path below.</span>
      </Show>
      <form
        class="flex gap-2"
        onSubmit={(event) => {
          event.preventDefault();
          // The server resolves the path and refuses one that is no folder.
          if (typed().trim() !== "") open(typed().trim());
        }}
      >
        <input
          aria-label="Go to a path"
          placeholder="Or type a path, such as /home/me/code"
          class="min-h-11 min-w-0 flex-1 rounded-box border border-line bg-panel px-3 py-2 font-code text-mono text-text placeholder:text-disabled desk:min-h-0 desk:py-1"
          value={typed()}
          onInput={(event) => setTyped(event.currentTarget.value)}
        />
        <Button type="submit" disabled={typed().trim() === ""}>
          Go
        </Button>
      </form>
      <Show when={props.create}>
        <input
          aria-label="Name of the new folder"
          placeholder="Name of the new folder"
          class="min-h-11 w-full rounded-box border border-line bg-panel px-3 py-2 text-body text-text placeholder:text-disabled desk:min-h-0 desk:py-1"
          value={name()}
          onInput={(event) => setName(event.currentTarget.value)}
        />
      </Show>
      <Failure message={problem()} />
      <div class="flex flex-wrap justify-end gap-2">
        <Button onClick={() => props.onCancel()}>Cancel</Button>
        <Button
          variant="primary"
          disabled={target() === undefined}
          onClick={() => {
            const path = target();
            if (path !== undefined)
              props.onPick(path, listing()?.git === true && props.create !== true);
          }}
        >
          {props.useLabel}
        </Button>
      </div>
    </div>
  );
}
