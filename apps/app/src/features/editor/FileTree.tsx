import type { Api } from "@calin/client/api/http";
import type { ChangeStatus } from "@calin/client/gen/ChangeStatus";
import type { SessionRepo } from "@calin/client/gen/SessionRepo";
import type { TreeEntry } from "@calin/client/gen/TreeEntry";
import { createEffect, createSignal, For, Show } from "solid-js";
import { Icon } from "../../ui/Icon";

/** The letter and colour of a changed file, as the tree marks it. */
const MARK: Readonly<Record<ChangeStatus, { letter: string; color: string }>> = {
  added: { letter: "A", color: "var(--c-diff-added)" },
  untracked: { letter: "A", color: "var(--c-diff-added)" },
  modified: { letter: "M", color: "var(--c-state-question)" },
  renamed: { letter: "R", color: "var(--c-state-question)" },
  deleted: { letter: "D", color: "var(--c-diff-removed)" },
};

export const dirKey = (repo: string, path: string): string => `${repo}\n${path}`;

type Listing = readonly TreeEntry[] | "loading" | { problem: string };

const messageOf = (error: unknown): string =>
  error instanceof Error ? error.message : String(error);

export type FileTreeProps = {
  task: string;
  api: Pick<Api, "listTree">;
  repos: readonly SessionRepo[];
  /** Changed files by `dirKey(repo id, path)`. */
  changed: ReadonlyMap<string, ChangeStatus>;
  /** The open file: its folders open so it shows. */
  reveal: { repo: string; path: string } | undefined;
  onOpen: (repo: SessionRepo, path: string) => void;
};

/**
 * The task's worktrees as a tree: each repo's folders read one level at a time when opened,
 * changed files marked with a letter. A file opens in the Editor.
 */
export function FileTree(props: FileTreeProps) {
  // What writers decide from: plain copies, so a write never reads the signals.
  let known = new Map<string, Listing>();
  let open = new Set<string>();
  const [listings, setListings] = createSignal<ReadonlyMap<string, Listing>>(known);
  const [opened, setOpened] = createSignal<ReadonlySet<string>>(open);
  const store = (key: string, listing: Listing) => {
    known = new Map(known).set(key, listing);
    setListings(known);
  };
  const toggle = (task: string, repo: string, path: string) => {
    const key = dirKey(repo, path);
    open = new Set(open);
    if (open.has(key)) open.delete(key);
    else {
      open.add(key);
      const listing = known.get(key);
      // Read once; read again only after a failure.
      if (listing === undefined || (typeof listing === "object" && "problem" in listing)) {
        store(key, "loading");
        props.api.listTree(task, repo, path).then(
          (entries) => store(key, entries),
          (error: unknown) => store(key, { problem: messageOf(error) }),
        );
      }
    }
    setOpened(open);
  };
  const selected = () =>
    props.reveal === undefined ? undefined : dirKey(props.reveal.repo, props.reveal.path);
  createEffect(
    () => ({ task: props.task, reveal: props.reveal }),
    ({ task, reveal }) => {
      if (reveal === undefined) return;
      const parts = reveal.path.split("/").slice(0, -1);
      const folders = ["", ...parts.map((_, at) => parts.slice(0, at + 1).join("/"))];
      for (const folder of folders)
        if (!open.has(dirKey(reveal.repo, folder))) toggle(task, reveal.repo, folder);
    },
  );
  // Each repo starts open, so the tree shows something at once.
  createEffect(
    () => ({ task: props.task, ids: props.repos.map((repo) => repo.id) }),
    ({ task, ids }) => {
      for (const id of ids) if (!known.has(dirKey(id, ""))) toggle(task, id, "");
    },
  );

  const Level = (level: { repo: SessionRepo; path: string; depth: number }) => {
    const listing = () => listings().get(dirKey(level.repo.id, level.path));
    const entries = () => {
      const now = listing();
      return Array.isArray(now) ? (now as readonly TreeEntry[]) : [];
    };
    const indent = { "padding-left": `${12 + level.depth * 12}px` };
    return (
      <>
        <Show when={listing() === "loading"}>
          <div class="py-1 pr-3 text-small text-muted" style={indent}>
            Loading…
          </div>
        </Show>
        <Show
          when={(() => {
            const now = listing();
            return typeof now === "object" && "problem" in now ? now.problem : undefined;
          })()}
        >
          {(problem) => (
            <div role="alert" class="py-1 pr-3 text-small text-error" style={indent}>
              {problem()}
            </div>
          )}
        </Show>
        <For each={entries()}>
          {(entry) => {
            const key = dirKey(level.repo.id, entry.path);
            const mark = () => props.changed.get(key);
            return entry.kind === "dir" ? (
              <>
                <button
                  type="button"
                  aria-expanded={opened().has(key) ? "true" : "false"}
                  class="flex min-h-11 w-full items-center gap-1 pr-3 text-left hover:bg-card desk:min-h-8"
                  style={indent}
                  onClick={() => toggle(props.task, level.repo.id, entry.path)}
                >
                  <Icon name={opened().has(key) ? "unfolded" : "folded"} size={16} />
                  <span class={["min-w-0 flex-1 truncate", { "text-muted": entry.ignored }]}>
                    {entry.name}/
                  </span>
                </button>
                <Show when={opened().has(key)}>
                  {Level({ repo: level.repo, path: entry.path, depth: level.depth + 1 })}
                </Show>
              </>
            ) : (
              <button
                type="button"
                class={[
                  "flex min-h-11 w-full items-center gap-2 pr-3 text-left desk:min-h-8",
                  selected() === key
                    ? "bg-selected shadow-[inset_2px_0_0_var(--c-accent)]"
                    : "hover:bg-card",
                ]}
                style={{ "padding-left": `${12 + level.depth * 12 + 20}px` }}
                aria-current={selected() === key ? "true" : undefined}
                onClick={() => props.onOpen(level.repo, entry.path)}
              >
                <span class={["min-w-0 flex-1 truncate", { "text-muted": entry.ignored }]}>
                  {entry.name}
                </span>
                <Show when={mark()}>
                  {(status) => (
                    <span class="flex-none" style={{ color: MARK[status()].color }}>
                      {MARK[status()].letter}
                    </span>
                  )}
                </Show>
              </button>
            );
          }}
        </For>
      </>
    );
  };

  return (
    <nav aria-label="Files of the task" class="py-2 font-code text-mono">
      <For each={props.repos}>
        {(repo) => {
          const key = dirKey(repo.id, "");
          return (
            <>
              <button
                type="button"
                aria-expanded={opened().has(key) ? "true" : "false"}
                class="flex min-h-11 w-full items-center gap-1 px-3 text-left text-muted hover:bg-card hover:text-text desk:min-h-8"
                onClick={() => toggle(props.task, repo.id, "")}
              >
                <Icon name={opened().has(key) ? "unfolded" : "folded"} size={16} />
                <span class="min-w-0 flex-1 truncate">{repo.name}</span>
              </button>
              <Show when={opened().has(key)}>{Level({ repo, path: "", depth: 1 })}</Show>
            </>
          );
        }}
      </For>
    </nav>
  );
}
