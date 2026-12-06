import type { JSX } from "@solidjs/web";
import { Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { FormFactorContext } from "../../app/formFactor";
import type { GithubTable } from "../../app/ui";
import { Choice } from "../../ui/Form";
import { Section } from "../../ui/Section";
import { SORT_LABEL, labelsIn, narrow, type Listed, type SortKey } from "./model";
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

const SORTS = Object.keys(SORT_LABEL) as SortKey[];

/**
 * What narrows and orders a table, the same for issues and pull requests: mine or all, one
 * label, and the sort. The choice is kept by the UI store, so it survives navigation.
 */
export function ListControls(props: {
  table: GithubTable;
  /** Every label the table's items carry. */
  labels: readonly string[];
  /** Who "mine" is; without it, "Mine" cannot be chosen. */
  viewer: string | undefined;
}) {
  const { ui } = useContext(AppDataContext);
  const view = () => ui.listView(props.table);
  // The chosen label stays on the list when no item carries it any more, so it can be cleared.
  const labels = () => {
    const chosen = view().label;
    return chosen === undefined || props.labels.includes(chosen)
      ? props.labels
      : [...props.labels, chosen];
  };
  return (
    <div class="flex flex-col gap-2 px-3 py-3 desk:mb-3 desk:flex-row desk:flex-wrap desk:items-center desk:gap-4 desk:px-0 desk:py-0">
      <Choice
        label="Show"
        options={[
          { value: "all", label: "All" },
          { value: "mine", label: "Mine", disabled: props.viewer === undefined },
        ]}
        value={view().mine ? "mine" : "all"}
        onChange={(value) => ui.setListView(props.table, { mine: value === "mine" })}
      />
      <Show when={labels().length > 0}>
        <Choice
          label="Label"
          options={[
            { value: "", label: "Any label" },
            ...labels().map((label) => ({ value: label, label })),
          ]}
          value={view().label ?? ""}
          onChange={(value) =>
            ui.setListView(props.table, { label: value === "" ? undefined : value })
          }
        />
      </Show>
      <Choice
        label="Sort"
        options={SORTS.map((value) => ({ value, label: SORT_LABEL[value] }))}
        value={view().sort}
        onChange={(sort) => ui.setListView(props.table, { sort })}
      />
    </div>
  );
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
  work: WorkStore;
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
    narrow(props.items ?? [], ui.listView(props.table), props.work.viewer(), props.of);
  const controls = () => (
    <Show when={(props.items?.length ?? 0) > 0}>
      <ListControls
        table={props.table}
        labels={labelsIn(props.items ?? [], props.of)}
        viewer={props.work.viewer()}
      />
    </Show>
  );
  const note = () => (
    <ListNote
      loading={props.items === undefined}
      error={props.items === undefined ? props.work.error() : undefined}
      empty={(props.items?.length ?? 0) > 0 ? props.noMatch : props.empty}
    />
  );
  const body = (draw: (items: readonly T[]) => JSX.Element) => (
    <Show when={shown().length > 0} fallback={note()}>
      {draw(shown())}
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
