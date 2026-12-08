import type { JSX } from "@solidjs/web";
import { Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { FormFactorContext } from "../../app/formFactor";
import type { GithubTable } from "../../app/ui";
import { Choice } from "../../ui/Form";
import { sortChoices, type GridColumn } from "../../ui/Grid";
import { Section } from "../../ui/Section";
import { nextSort, type SortKeys, type TableOrder } from "../../ui/sort";
import { SortBy } from "../../ui/SortBy";
import { narrow, type Listed } from "./model";
import type { WorkStore } from "./work";

/** The text of a list that has no row: loading, an error, or nothing. */
export function ListNote(props: { loading: boolean; error?: string; empty: string }) {
  return (
    <Show
      when={props.error === undefined}
      fallback={
        <p role="alert" class="m-0 px-4 py-3 text-error">
          {props.error}
        </p>
      }
    >
      <p class="m-0 px-4 py-3 text-muted">{props.loading ? "Loading…" : props.empty}</p>
    </Show>
  );
}

/**
 * What narrows a table, the same for issues and pull requests: mine or all. The order is chosen
 * on the table's headers (`useSort`). Both are kept by the UI store, so they survive navigation.
 */
export function ListControls(props: {
  table: GithubTable;
  /** Who "mine" is; without it, "Mine" cannot be chosen. */
  viewer: string | undefined;
}) {
  const { ui } = useContext(AppDataContext);
  const view = () => ui.listView(props.table);
  return (
    <div class="flex flex-col gap-2 px-3 py-3 desk:mb-3 desk:flex-row desk:flex-wrap desk:items-center desk:gap-4 desk:px-0 desk:py-0">
      <Choice
        label="Show"
        options={[
          { value: "all", label: "All" },
          { value: "mine", label: "Mine", disabled: props.viewer === undefined },
        ]}
        // Mine is the default, and shown as chosen only once the server says who "me" is.
        value={view().mine && props.viewer !== undefined ? "mine" : "all"}
        onChange={(value) => ui.setListView(props.table, { mine: value === "mine", picked: true })}
      />
    </div>
  );
}

/** The order of one of the two tables, kept in the UI store (the shape `Grid` and "Sort by" read). */
export function useSort(table: GithubTable): TableOrder {
  const { ui } = useContext(AppDataContext);
  return {
    sort: () => ui.listView(table).sort,
    onSort: (column) => ui.setListView(table, { sort: nextSort(ui.listView(table).sort, column) }),
    set: (sort) => ui.setListView(table, { sort }),
  };
}

/**
 * One of the two GitHub tables: the filter row, then the table on the desk or the cards in a
 * foldable section on a phone. It narrows and orders the items by the kept view; the table and
 * the cards are drawn by the caller.
 */
export function WorkList<T>(props: {
  table: GithubTable;
  /** The section's title on a phone. */
  title: string;
  items: readonly T[] | undefined;
  of: (item: T) => Listed;
  /** What each sortable column orders by. */
  sortKeys: SortKeys<T>;
  /** The table's columns: a phone lists the sortable ones in "Sort by". */
  columns: readonly GridColumn[];
  work: WorkStore;
  /** True while only part of the items is shown and the rest is still being read. */
  loadingOthers?: boolean;
  /** Said when GitHub has no item at all. */
  empty: string;
  /** Said when items exist but the view keeps none. */
  noMatch: string;
  drawTable: (items: readonly T[]) => JSX.Element;
  cards: (items: readonly T[]) => JSX.Element;
}) {
  const { ui } = useContext(AppDataContext);
  const { desk } = useContext(FormFactorContext);
  const shown = () =>
    narrow(
      props.items ?? [],
      ui.listView(props.table),
      props.work.viewer(),
      props.of,
      props.sortKeys,
    );
  const order = useSort(props.table);
  const controls = () => (
    <Show when={(props.items?.length ?? 0) > 0}>
      <ListControls table={props.table} viewer={props.work.viewer()} />
      <Show when={!desk() && sortChoices(props.columns)}>
        {(choices) => <SortBy choices={choices()} order={order} />}
      </Show>
    </Show>
  );
  const note = () => (
    <ListNote
      loading={props.items === undefined || (props.loadingOthers === true && !props.items.length)}
      error={props.items === undefined ? props.work.error() : undefined}
      empty={(props.items?.length ?? 0) > 0 ? props.noMatch : props.empty}
    />
  );
  // The others are still on their way: said under the rows, in the view that would show them.
  const body = (draw: (items: readonly T[]) => JSX.Element) => (
    <Show when={shown().length > 0} fallback={note()}>
      {draw(shown())}
      <Show when={props.loadingOthers === true && !ui.listView(props.table).mine}>
        <p class="m-0 px-4 py-3 text-small text-muted">Loading the others…</p>
      </Show>
    </Show>
  );
  return (
    <Show
      when={desk()}
      fallback={
        <Section
          title={props.title}
          count={props.items === undefined ? undefined : shown().length}
          open={!ui.isFolded(`github:${props.table}`)}
          onToggle={() => ui.toggleFold(`github:${props.table}`)}
        >
          {controls()}
          {body(props.cards)}
        </Section>
      }
    >
      {controls()}
      {body(props.drawTable)}
    </Show>
  );
}
