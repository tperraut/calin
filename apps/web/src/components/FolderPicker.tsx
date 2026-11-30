import type { JSX } from "@solidjs/web";
import { createSignal, createUniqueId, For, onSettled, Show } from "solid-js";
import type { FolderListing } from "../gen/FolderListing";
import { errorMessage } from "../lib/errors";
import { Icon } from "./Icon";

/** Reads one folder of the server's machine (`GET /folders`). */
export type ListFolders = (path: string | undefined, hidden: boolean) => Promise<FolderListing>;

/** Each folder on the way from the root to `path`, with the path that opens it. */
export function crumbs(path: string): Array<{ name: string; path: string }> {
  const names = path.split("/").filter((name) => name !== "");
  return [
    { name: "/", path: "/" },
    ...names.map((name, at) => ({ name, path: `/${names.slice(0, at + 1).join("/")}` })),
  ];
}

/**
 * Browses the server's folders, one level at a time, and picks one
 * (workspace spec, section 6): a breadcrumb, the sub-folders (clones marked),
 * a field to type a path, and "Select this folder". Inline, not a dialog: it
 * opens under the field it fills, which keeps the page around it in view.
 */
export function FolderPicker(props: {
  /** What the picker is for, as its region's name: "Choose the home repo". */
  label: string;
  /** Where it opens; the user's home when absent or not absolute. */
  start?: string;
  list: ListFolders;
  /** The primary button's words. */
  selectLabel?: string;
  onSelect: (path: string) => void;
  onCancel: () => void;
}) {
  const [listing, setListing] = createSignal<FolderListing>();
  const [failure, setFailure] = createSignal<string>();
  const [busy, setBusy] = createSignal(false);
  const [hidden, setHidden] = createSignal(false);
  const [typed, setTyped] = createSignal("");
  const typedId = createUniqueId();
  const listId = createUniqueId();
  let opened = 0;

  async function open(path: string | undefined): Promise<void> {
    const ticket = ++opened;
    setBusy(true);
    setFailure(undefined);
    try {
      const next = await props.list(path, hidden());
      // A slower answer to an earlier click does not replace the folder asked for last.
      if (ticket !== opened) return;
      setListing(next);
      setTyped(next.path);
    } catch (error) {
      if (ticket === opened) setFailure(errorMessage(error));
    } finally {
      if (ticket === opened) setBusy(false);
    }
  }

  onSettled(() => {
    const start = props.start?.trim();
    void open(start?.startsWith("/") ? start : undefined);
  });

  const here = (): string | undefined => listing()?.path;

  function goTyped(): void {
    if (typed().trim() !== "") void open(typed().trim());
  }

  return (
    <section
      aria-label={props.label}
      aria-busy={busy() ? "true" : "false"}
      class="flex flex-col gap-2 rounded-md border border-line bg-surface p-2"
      data-part="folder-picker"
      onKeyDown={(event) => {
        if (event.key !== "Escape") return;
        event.stopPropagation();
        props.onCancel();
      }}
    >
      {/* Not a form: the picker sits inside the Settings form, and forms do not nest. */}
      <div class="flex gap-2">
        <label for={typedId} class="sr-only">
          Go to folder
        </label>
        <input
          id={typedId}
          type="text"
          class="field h-11 min-w-0 flex-1 px-3 font-mono text-sm"
          placeholder="/home/you/code"
          autocomplete="off"
          autocapitalize="off"
          spellcheck={false}
          value={typed()}
          onInput={(event) => setTyped(event.currentTarget.value)}
          onKeyDown={(event) => {
            if (event.key !== "Enter") return;
            // Enter goes to the folder typed; it never submits the form around the picker.
            event.preventDefault();
            goTyped();
          }}
        />
        <button
          type="button"
          class="btn shrink-0"
          disabled={typed().trim() === ""}
          onClick={goTyped}
        >
          Go
        </button>
      </div>
      <Show when={listing()}>
        {(shown) => (
          <nav aria-label="Folder path" class="flex min-w-0 flex-wrap items-center gap-0.5 text-sm">
            <For each={crumbs(shown().path)}>
              {(crumb, at) => (
                <>
                  <Show when={at() > 1}>
                    <span aria-hidden="true" class="text-muted">
                      /
                    </span>
                  </Show>
                  <button
                    type="button"
                    class="flex min-h-11 items-center rounded px-1.5 font-mono hover:bg-sunken lg:min-h-8"
                    aria-current={crumb.path === shown().path ? "location" : undefined}
                    onClick={() => void open(crumb.path)}
                  >
                    {crumb.name}
                  </button>
                </>
              )}
            </For>
          </nav>
        )}
      </Show>
      <Show when={failure()}>
        {(message) => (
          <p role="alert" class="text-sm wrap-break-word text-tone-danger">
            {message()}
          </p>
        )}
      </Show>
      <Show when={listing()}>
        {(shown) => (
          <>
            <ul
              id={listId}
              aria-label={`Folders in ${shown().path}`}
              class="max-h-72 divide-y divide-line overflow-y-auto overscroll-contain rounded border border-line"
            >
              <Show when={shown().parent}>
                {(parent) => (
                  <li>
                    <button
                      type="button"
                      class="flex min-h-11 w-full items-center gap-2 px-3 text-left text-sm text-muted -outline-offset-2 hover:bg-sunken lg:min-h-9"
                      onClick={() => void open(parent())}
                    >
                      <Icon name="up" class="size-4" />
                      Parent folder
                    </button>
                  </li>
                )}
              </Show>
              <For
                each={shown().folders}
                fallback={<li class="px-3 py-2 text-sm text-muted">No folder here.</li>}
              >
                {(entry) => (
                  <li>
                    <button
                      type="button"
                      class="flex min-h-11 w-full min-w-0 items-center gap-2 px-3 text-left text-sm -outline-offset-2 hover:bg-sunken lg:min-h-9"
                      onClick={() => void open(`${shown().path.replace(/\/$/, "")}/${entry.name}`)}
                    >
                      <Icon name={entry.git ? "repo" : "folder"} class="size-4 text-muted" />
                      <span class="min-w-0 flex-1 truncate font-mono">{entry.name}</span>
                      <Show when={entry.git}>
                        <span class="shrink-0 rounded-full bg-sunken px-2 text-xs text-muted">
                          git repo
                        </span>
                      </Show>
                    </button>
                  </li>
                )}
              </For>
            </ul>
            <Show when={shown().truncated}>
              <p class="text-xs text-muted">
                Only the first 1000 folders are listed: type the path to go further.
              </p>
            </Show>
          </>
        )}
      </Show>
      <Show when={!listing() && busy()}>
        <p class="text-sm text-muted">Reading the folder…</p>
      </Show>
      <div class="flex flex-wrap items-center gap-2">
        <label class="flex min-h-11 items-center gap-2 text-sm lg:min-h-8">
          <input
            type="checkbox"
            checked={hidden()}
            onChange={(event) => {
              setHidden(event.currentTarget.checked);
              void open(here());
            }}
          />
          Show hidden folders
        </label>
        <span class="flex-1" />
        <button type="button" class="btn" onClick={() => props.onCancel()}>
          Cancel
        </button>
        <button
          type="button"
          class="btn btn-primary"
          disabled={here() === undefined || busy()}
          onClick={() => {
            const path = here();
            if (path !== undefined) props.onSelect(path);
          }}
        >
          {props.selectLabel ?? "Select this folder"}
        </button>
      </div>
    </section>
  );
}

/**
 * A path field's row with Browse… beside it; the picker opens under the row
 * and gives the folder it selects to `onPick`. Every path field that names a
 * folder of the server uses it.
 */
export function BrowsablePath(props: {
  /** The field itself, which keeps its own label, value and errors. */
  children: JSX.Element;
  /** Where the picker opens. */
  value: string;
  list: ListFolders;
  pickerLabel: string;
  selectLabel?: string;
  onPick: (path: string) => void;
}) {
  const [browsing, setBrowsing] = createSignal(false);
  return (
    <>
      <div class="flex gap-2">
        {props.children}
        <button
          type="button"
          class="btn shrink-0"
          aria-expanded={browsing() ? "true" : "false"}
          onClick={() => setBrowsing(!browsing())}
        >
          Browse…
        </button>
      </div>
      <Show when={browsing()}>
        <FolderPicker
          label={props.pickerLabel}
          start={props.value}
          list={props.list}
          selectLabel={props.selectLabel}
          onSelect={(path) => {
            setBrowsing(false);
            props.onPick(path);
          }}
          onCancel={() => setBrowsing(false)}
        />
      </Show>
    </>
  );
}
