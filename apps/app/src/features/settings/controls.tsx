// What only the settings pages need: check boxes, text and number inputs, the Save bar and the
// table. Page, Card, Field and Choice are the shared ones in `ui/Form`.
import type { JSX } from "@solidjs/web";
import type { Settings } from "@calin/client/gen/Settings";
import { For, Show, type Accessor } from "solid-js";
import { PairLink } from "../../app/NotPaired";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Form";
import { content, Grid, GridRow, idOf, type CellContent, type GridColumn } from "../../ui/Grid";
import { sorted, useTableSort, type SortKeys } from "../../ui/sort";
import type { SettingsStore } from "./store";

const INPUT =
  "min-h-11 w-full rounded-box border border-line bg-panel px-3 py-2 text-body text-text placeholder:text-disabled desk:min-h-0 desk:py-1";

/** A check box with its words. */
export function Check(props: {
  label: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
  disabled?: boolean;
}) {
  return (
    <label class="flex min-h-11 items-center gap-2 desk:min-h-0">
      <input
        type="checkbox"
        class="size-5 flex-none accent-accent desk:size-4"
        checked={props.checked}
        disabled={props.disabled}
        onChange={(event) => props.onChange(event.currentTarget.checked)}
      />
      {props.label}
    </label>
  );
}

/** A line of text. */
export function TextInput(props: {
  label: string;
  value: string;
  onInput: (value: string) => void;
  placeholder?: string;
  mono?: boolean;
}) {
  return (
    <input
      aria-label={props.label}
      class={[INPUT, props.mono === true && "font-code text-mono"]}
      value={props.value}
      placeholder={props.placeholder}
      onInput={(event) => props.onInput(event.currentTarget.value)}
    />
  );
}

/** Several lines of text. */
export function TextArea(props: {
  label: string;
  value: string;
  onInput: (value: string) => void;
  rows?: number;
}) {
  return (
    <textarea
      aria-label={props.label}
      rows={props.rows ?? 4}
      class={[INPUT, "resize-y"]}
      value={props.value}
      onInput={(event) => props.onInput(event.currentTarget.value)}
    />
  );
}

/** A whole number, with its unit after it. */
export function NumberInput(props: {
  label: string;
  value: number;
  unit: string;
  onChange: (value: number) => void;
}) {
  return (
    <div class="flex items-center gap-2">
      <input
        aria-label={props.label}
        inputmode="numeric"
        class={[INPUT, "w-20! flex-none"]}
        value={String(props.value)}
        onInput={(event) => {
          const parsed = Number.parseInt(event.currentTarget.value, 10);
          if (Number.isFinite(parsed) && parsed >= 0) props.onChange(parsed);
        }}
      />
      <span class="text-muted">{props.unit}</span>
    </div>
  );
}

/** A muted line of explanation. */
export function Note(props: { children: JSX.Element }) {
  return <p class="m-0 px-4 py-3 text-small text-muted">{props.children}</p>;
}

/** Why a browser that is not paired cannot change settings. */
export function NotPairedNote() {
  return (
    <span role="status" class="text-small text-question">
      This browser is not paired with Calin, so it cannot change settings. <PairLink />.
    </span>
  );
}

/**
 * Save and Discard for the settings edited so far, and what happened to the last save. The
 * browser must be paired to save; when it is not, the bar says so instead of failing.
 */
export function SaveBar(props: { store: SettingsStore }) {
  const notice = () => props.store.notice();
  return (
    <div class="flex flex-wrap items-center gap-3">
      <Button
        variant="primary"
        disabled={!props.store.dirty() || notice()?.kind === "saving" || !props.store.canSave()}
        onClick={() => void props.store.save()}
      >
        Save
      </Button>
      <Button disabled={!props.store.dirty()} onClick={() => props.store.discard()}>
        Discard
      </Button>
      <Show when={props.store.dirty() && notice() === undefined}>
        <span class="text-small text-muted">Not saved yet.</span>
      </Show>
      <Show when={!props.store.canSave()}>
        <NotPairedNote />
      </Show>
      <Show when={notice()}>
        {(shown) => (
          <span
            role={shown().kind === "failed" ? "alert" : "status"}
            class={[
              "min-w-0 text-small",
              shown().kind === "failed"
                ? "text-error"
                : shown().kind === "saved"
                  ? "text-done"
                  : "text-muted",
            ]}
          >
            {shown().text}
          </span>
        )}
      </Show>
    </div>
  );
}

/** What a page edits, once the server answered; until then a line says it is reading, or why not. */
export function WhenLoaded(props: {
  store: SettingsStore;
  children: (settings: Accessor<Settings>) => JSX.Element;
}) {
  return (
    <Show
      when={props.store.draft()}
      fallback={
        <Show
          when={props.store.problem()}
          fallback={<p class="m-0 text-muted">Reading the settings…</p>}
        >
          {(why) => (
            <p role="alert" class="m-0 text-error">
              The settings could not be read: {why()}
            </p>
          )}
        </Show>
      }
    >
      {(settings) => props.children(settings)}
    </Show>
  );
}

/**
 * Rows of cells: a table on the desk (its columns resize, and the sizes are kept under the
 * table's label), and on a phone one block per row (first cell as its title, the others under
 * it, each named by its column). `keys` says what each column marked `sortable` orders by: its
 * header (or "Sort by" on a phone) then orders the rows, and no sort keeps the order of `rows`,
 * for as long as the table is on screen. `below` draws more under a row, such as what unfolds
 * from it.
 */
export function Table<T>(props: {
  label: string;
  columns: readonly GridColumn[];
  rows: readonly T[];
  /** The content of a row's cells by column id (the column's `id`, or its header text). */
  cells: (row: T) => Record<string, CellContent>;
  keys?: SortKeys<T>;
  below?: (row: T) => JSX.Element;
}) {
  const order = useTableSort();
  const ordered = () => sorted(props.rows, order.sort(), props.keys ?? {});
  return (
    <Show when={props.rows.length > 0}>
      <Card>
        <Grid
          label={props.label}
          table={`settings:${props.label}`}
          columns={props.columns}
          order={props.keys === undefined ? undefined : order}
          bare
        >
          <For each={ordered()}>
            {(row) => {
              const cells = props.cells(row);
              return (
                <div>
                  <GridRow
                    cells={cells}
                    phone={() => (
                      // The phone keeps the columns' default order: its first cell is the title.
                      <div role="row" class="flex flex-col gap-1 border-t border-line px-4 py-3">
                        <For each={props.columns.map((column, index) => idOf(column, index))}>
                          {(id, index) => (
                            <div
                              role="cell"
                              class={index() === 0 ? "font-medium" : "text-small text-muted"}
                            >
                              {content(cells[id])}
                            </div>
                          )}
                        </For>
                      </div>
                    )}
                  />
                  {props.below?.(row)}
                </div>
              );
            }}
          </For>
        </Grid>
      </Card>
    </Show>
  );
}
