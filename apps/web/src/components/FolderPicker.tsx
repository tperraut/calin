import type { JSX } from "@solidjs/web";
import {
  createSignal,
  createUniqueId,
  For,
  onSettled,
  Show,
  type Accessor,
  type Setter,
} from "solid-js";
import type { FolderListing } from "@calin/client/gen/FolderListing";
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

/** The path typed to go to. Not a form: the picker sits inside the Settings form, and forms do not nest. */
function PathInput(props: {
  value: string;
  onInput: (value: string) => void;
  onGo: (path: string) => void;
}) {
  const id = createUniqueId();
  const go = (): void => {
    if (props.value.trim() !== "") props.onGo(props.value.trim());
  };
  return (
    <div class="flex gap-2">
      <label for={id} class="sr-only">
        Go to folder
      </label>
      <input
        id={id}
        type="text"
        class="field h-11 min-w-0 flex-1 px-3 font-mono text-sm"
        placeholder="/home/you/code"
        autocomplete="off"
        autocapitalize="off"
        spellcheck={false}
        value={props.value}
        onInput={(event) => props.onInput(event.currentTarget.value)}
        onKeyDown={(event) => {
          if (event.key !== "Enter") return;
          // Enter goes to the folder typed; it never submits the form around the picker.
          event.preventDefault();
          go();
        }}
      />
      <button type="button" class="btn shrink-0" disabled={props.value.trim() === ""} onClick={go}>
        Go
      </button>
    </div>
  );
}

/** Hidden folders on or off, Cancel, and the button that picks the folder on screen. */
function PickerActions(props: {
  hidden: boolean;
  canSelect: boolean;
  selectLabel: string;
  onHidden: (shown: boolean) => void;
  onCancel: () => void;
  onSelect: () => void;
}) {
  return (
    <div class="flex flex-wrap items-center gap-2">
      <label class="flex min-h-11 items-center gap-2 text-sm lg:min-h-8">
        <input
          type="checkbox"
          checked={props.hidden}
          onChange={(event) => props.onHidden(event.currentTarget.checked)}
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
        disabled={!props.canSelect}
        onClick={() => props.onSelect()}
      >
        {props.selectLabel}
      </button>
    </div>
  );
}

/** Each folder on the way to `path`, as a button that opens it. */
function Breadcrumb(props: { path: string; onOpen: (path: string) => void }) {
  return (
    <nav aria-label="Folder path" class="flex min-w-0 flex-wrap items-center gap-0.5 text-sm">
      <For each={crumbs(props.path)}>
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
              aria-current={crumb.path === props.path ? "location" : undefined}
              onClick={() => props.onOpen(crumb.path)}
            >
              {crumb.name}
            </button>
          </>
        )}
      </For>
    </nav>
  );
}

/** The parent, then each sub-folder of the listing, clones marked; a tap opens one. */
function FolderList(props: { listing: FolderListing; onOpen: (path: string) => void }) {
  const into = (name: string): string => `${props.listing.path.replace(/\/$/, "")}/${name}`;
  return (
    <>
      <ul
        aria-label={`Folders in ${props.listing.path}`}
        class="max-h-72 divide-y divide-line overflow-y-auto overscroll-contain rounded border border-line"
      >
        <Show when={props.listing.parent}>
          {(parent) => (
            <li>
              <button
                type="button"
                class="flex min-h-11 w-full items-center gap-2 px-3 text-left text-sm text-muted -outline-offset-2 hover:bg-sunken lg:min-h-9"
                onClick={() => props.onOpen(parent())}
              >
                <Icon name="up" class="size-4" />
                Parent folder
              </button>
            </li>
          )}
        </Show>
        <For
          each={props.listing.folders}
          fallback={<li class="px-3 py-2 text-sm text-muted">No folder here.</li>}
        >
          {(entry) => (
            <li>
              <button
                type="button"
                class="flex min-h-11 w-full min-w-0 items-center gap-2 px-3 text-left text-sm -outline-offset-2 hover:bg-sunken lg:min-h-9"
                onClick={() => props.onOpen(into(entry.name))}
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
      <Show when={props.listing.truncated}>
        <p class="text-xs text-muted">Not every folder is listed: type the path to go further.</p>
      </Show>
    </>
  );
}

/** The folder on screen, and reading another; only the answer to the last request shows. */
class FolderBrowser {
  readonly listing: Accessor<FolderListing | undefined>;
  readonly failure: Accessor<string | undefined>;
  readonly busy: Accessor<boolean>;
  readonly hidden: Accessor<boolean>;
  readonly typed: Accessor<string>;
  readonly setHidden: Setter<boolean>;
  readonly setTyped: Setter<string>;
  private readonly setListing: Setter<FolderListing | undefined>;
  private readonly setFailure: Setter<string | undefined>;
  private readonly setBusy: Setter<boolean>;
  private readonly list: ListFolders;
  private opened = 0;

  constructor(list: ListFolders) {
    this.list = list;
    [this.listing, this.setListing] = createSignal<FolderListing>();
    [this.failure, this.setFailure] = createSignal<string>();
    [this.busy, this.setBusy] = createSignal(false);
    [this.hidden, this.setHidden] = createSignal(false);
    [this.typed, this.setTyped] = createSignal("");
  }

  // `showHidden` is an argument: a signal written in the same tick still reads its old value.
  async open(path: string | undefined, showHidden = this.hidden()): Promise<void> {
    const ticket = ++this.opened;
    this.setBusy(true);
    this.setFailure(undefined);
    try {
      const next = await this.list(path, showHidden);
      // A slower answer to an earlier click does not replace the folder asked for last.
      if (ticket !== this.opened) return;
      this.setListing(next);
      this.setTyped(next.path);
    } catch (error) {
      if (ticket === this.opened) this.setFailure(errorMessage(error));
    } finally {
      if (ticket === this.opened) this.setBusy(false);
    }
  }
}

/** A typed start, when it is an absolute path; else the server's own start, the user's home. */
const absoluteOrHome = (start: string | undefined): string | undefined => {
  const path = start?.trim();
  return path?.startsWith("/") ? path : undefined;
};

const pseudoBoolean = (on: boolean): "true" | "false" => (on ? "true" : "false");

/** A handler that runs `run` on Escape and keeps the key from closing what is around. */
const onEscape =
  (run: () => void) =>
  (event: KeyboardEvent): void => {
    if (event.key !== "Escape") return;
    event.stopPropagation();
    run();
  };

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
  const browser = new FolderBrowser(props.list);
  const { listing, failure, busy, hidden, typed } = browser;
  const open = (path: string | undefined, showHidden?: boolean): Promise<void> =>
    browser.open(path, showHidden);

  onSettled(() => void open(absoluteOrHome(props.start)));

  const here = (): string | undefined => listing()?.path;

  return (
    <section
      aria-label={props.label}
      aria-busy={pseudoBoolean(busy())}
      class="flex flex-col gap-2 rounded-md border border-line bg-surface p-2"
      data-part="folder-picker"
      onKeyDown={onEscape(() => props.onCancel())}
    >
      <PathInput value={typed()} onInput={browser.setTyped} onGo={(path) => void open(path)} />
      <Show when={listing()}>
        {(shown) => <Breadcrumb path={shown().path} onOpen={(path) => void open(path)} />}
      </Show>
      <Show when={failure()}>
        {(message) => (
          <p role="alert" class="text-sm wrap-break-word text-tone-danger">
            {message()}
          </p>
        )}
      </Show>
      <Show when={listing()}>
        {(shown) => <FolderList listing={shown()} onOpen={(path) => void open(path)} />}
      </Show>
      <Show when={!listing() && busy()}>
        <p class="text-sm text-muted">Reading the folder…</p>
      </Show>
      <PickerActions
        hidden={hidden()}
        canSelect={here() !== undefined && !busy()}
        selectLabel={props.selectLabel ?? "Select this folder"}
        onHidden={(shown) => {
          browser.setHidden(shown);
          void open(here(), shown);
        }}
        onCancel={() => props.onCancel()}
        onSelect={() => props.onSelect(listing()?.path ?? "/")}
      />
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
