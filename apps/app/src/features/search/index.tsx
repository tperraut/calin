// Search across tasks, pull requests, issues and actions (`/search`, CTRL K): type, move with
// the arrow keys, press Enter to open the result's address, Esc to go back.
import { useNavigate } from "@solidjs/router";
import { createMemo, createSignal, For, onSettled, Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { ariaBool } from "../../ui/aria";
import { Chip } from "../../ui/Chip";
import { workStoreOf } from "../github/work";
import {
  actionResults,
  issueResults,
  pullResults,
  search,
  taskResults,
  type Result,
} from "./model";

/** `/search`. */
export function SearchPage() {
  const { api, sessions } = useContext(AppDataContext);
  const navigate = useNavigate();
  const work = workStoreOf(api);
  const [query, setQuery] = createSignal("");
  const [chosen, setChosen] = createSignal(0);
  let input: HTMLInputElement | undefined;
  onSettled(() => {
    // The search looks through every issue, not only the viewer's own.
    work.needEveryIssue("search", true);
    void work.refresh();
    input?.focus();
    return () => work.needEveryIssue("search", false);
  });
  const all = createMemo((): Result[] => [
    ...taskResults(sessions.list()),
    ...pullResults(work.pulls() ?? [], work),
    ...issueResults(work.issues() ?? [], work),
    ...actionResults(),
  ]);
  const results = createMemo(() => search(query(), all()));
  const current = () => Math.min(chosen(), Math.max(0, results().length - 1));
  const move = (by: 1 | -1) => {
    const count = results().length;
    if (count > 0) setChosen((current() + by + count) % count);
    document.getElementById(`result-${current()}`)?.scrollIntoView?.({ block: "nearest" });
  };
  const onKeyDown = (event: KeyboardEvent) => {
    if (event.key === "ArrowDown") move(1);
    else if (event.key === "ArrowUp") move(-1);
    else if (event.key === "Enter") {
      const result = results()[current()];
      if (result !== undefined) navigate(result.to);
    } else if (event.key === "Escape") navigate(-1);
    else return;
    event.preventDefault();
  };
  return (
    <div class="mx-auto flex w-full max-w-160 flex-col gap-3 p-3 desk:mt-8 desk:p-0">
      <input
        ref={(element) => (input = element)}
        role="combobox"
        aria-expanded="true"
        aria-controls="search-results"
        aria-activedescendant={`result-${current()}`}
        aria-label="Search tasks, pull requests, issues and actions"
        placeholder="Search tasks, pull requests, issues and actions"
        class="min-h-11 w-full rounded-box border border-line bg-panel px-4 py-3 text-body text-text placeholder:text-disabled desk:min-h-0 desk:py-2"
        value={query()}
        onInput={(event) => {
          setQuery(event.currentTarget.value);
          setChosen(0);
        }}
        onKeyDown={onKeyDown}
      />
      <div
        id="search-results"
        role="listbox"
        aria-label="Results"
        class="overflow-hidden rounded-box border border-line bg-card desk:max-h-104 desk:overflow-y-auto"
      >
        <For each={results()}>
          {(result, index) => (
            <a
              id={`result-${index()}`}
              role="option"
              href={result.to}
              aria-selected={ariaBool(index() === current())}
              class={[
                "flex min-h-11 items-center gap-3 border-t border-divider px-4 py-2 text-body text-text first:border-t-0 hover:text-text desk:min-h-8",
                index() === current()
                  ? "bg-selected shadow-[inset_2px_0_0_var(--c-accent)]"
                  : "hover:bg-selected",
              ]}
              onMouseMove={() => setChosen(index())}
            >
              <Chip>{result.group}</Chip>
              <span class="min-w-0 flex-1 break-words">{result.label}</span>
              <Show when={result.detail}>
                {(detail) => <span class="flex-none text-small text-muted">{detail()}</span>}
              </Show>
              <Show when={result.keys}>
                {(keys) => <span class="flex-none font-code text-mono text-muted">{keys()}</span>}
              </Show>
            </a>
          )}
        </For>
        <Show when={results().length === 0}>
          <p class="m-0 px-4 py-3 text-muted">
            No result. Try a task title, an issue number or an action.
          </p>
        </Show>
      </div>
      <p class="m-0 hidden text-small text-muted desk:block">
        ↑ ↓ to move · Enter to open · Esc to close
      </p>
    </div>
  );
}
