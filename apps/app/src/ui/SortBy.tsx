import { For } from "solid-js";
import type { TableOrder } from "./sort";

/** One column a phone can order the cards by: the id of its sort key and the header's text. */
export type SortChoice = { id: string; label: string };

/**
 * "Sort by" for a table that is cards on a phone and so has no headers: a select of the sortable
 * columns and a button for the direction, in one line. It shares the table's `order`.
 */
export function SortBy(props: { choices: readonly SortChoice[]; order: TableOrder }) {
  const sort = () => props.order.sort();
  const flipped = () => (sort()?.direction === "asc" ? "desc" : "asc");
  return (
    <div class="flex items-center gap-2 px-3 py-3">
      <select
        aria-label="Sort by"
        class="min-h-11 min-w-0 flex-1 cursor-pointer rounded-box border border-line bg-panel px-3 text-body text-text"
        onChange={(event) => {
          const column = event.currentTarget.value;
          props.order.set(column === "" ? undefined : { column, direction: "asc" });
        }}
      >
        <option value="" selected={sort() === undefined}>
          Default order
        </option>
        <For each={props.choices}>
          {(choice) => (
            <option value={choice.id} selected={sort()?.column === choice.id}>
              {choice.label}
            </option>
          )}
        </For>
      </select>
      <button
        type="button"
        aria-label={`Direction: ${sort()?.direction === "desc" ? "descending" : "ascending"}`}
        disabled={sort() === undefined}
        class="flex min-h-11 min-w-11 flex-none cursor-pointer items-center justify-center rounded-box border border-line text-text hover:bg-selected disabled:border-raised disabled:text-disabled disabled:hover:bg-transparent"
        onClick={() => {
          const current = sort();
          if (current !== undefined) props.order.set({ ...current, direction: flipped() });
        }}
      >
        <span aria-hidden="true">{sort()?.direction === "desc" ? "↓" : "↑"}</span>
      </button>
    </div>
  );
}
