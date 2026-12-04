// The parts every settings page is made of: a title, cards of fields, choices as buttons, text
// and number inputs, and the Save bar. One place, so every page has the same sizes.
import type { JSX } from "@solidjs/web";
import type { Settings } from "@calin/client/gen/Settings";
import { For, Show, useContext, type Accessor } from "solid-js";
import { FormFactorContext } from "../../app/formFactor";
import { Button } from "../../ui/Button";
import { Cell, GridRow } from "../github/Grid";
import type { SettingsStore } from "./store";

const INPUT =
  "min-h-11 w-full rounded-box border border-line bg-panel px-3 py-2 text-body text-text placeholder:text-disabled desk:min-h-0 desk:py-1";

/** A page: its title and a short line under it, then its cards. */
export function Page(props: {
  title: string;
  lead?: string;
  actions?: JSX.Element;
  children: JSX.Element;
}) {
  return (
    <div class="mx-auto flex w-full max-w-240 flex-col gap-4 p-4 desk:p-6">
      <div class="flex flex-wrap items-center gap-3">
        <h1 class="m-0 hidden min-w-0 flex-1 text-heading font-semibold desk:block">
          {props.title}
        </h1>
        {props.actions}
      </div>
      <Show when={props.lead}>{(lead) => <p class="m-0 text-muted">{lead()}</p>}</Show>
      {props.children}
    </div>
  );
}

/** A titled card of fields or rows. */
export function Card(props: { title?: string; count?: JSX.Element; children: JSX.Element }) {
  return (
    <section
      aria-label={props.title}
      class="overflow-hidden rounded-box border border-line bg-card"
    >
      <Show when={props.title}>
        {(title) => (
          <div class="flex items-center justify-between gap-2 bg-window px-4 py-3 text-caption uppercase text-muted desk:py-2">
            <span>{title()}</span>
            <span>{props.count}</span>
          </div>
        )}
      </Show>
      {props.children}
    </section>
  );
}

/** One setting: its name and what it does on the left (above, on a phone), its control on the right. */
export function Field(props: { label: string; hint?: string; children: JSX.Element }) {
  return (
    <div class="flex flex-col gap-2 border-t border-line px-4 py-3 first:border-t-0 desk:flex-row desk:gap-4">
      <div class="min-w-0 desk:w-64 desk:flex-none">
        <div class="font-medium">{props.label}</div>
        <Show when={props.hint}>{(hint) => <div class="text-small text-muted">{hint()}</div>}</Show>
      </div>
      <div class="flex min-w-0 flex-1 flex-col gap-2">{props.children}</div>
    </div>
  );
}

/** A row of choices as buttons (a few values never need a dropdown); the chosen one is marked. */
export function Choice<T extends string>(props: {
  label: string;
  options: readonly { value: T; label: string; disabled?: boolean }[];
  value: T | undefined;
  onChange: (value: T) => void;
}) {
  return (
    <div role="group" aria-label={props.label} class="flex flex-wrap gap-2">
      <For each={props.options}>
        {(option) => (
          <Button
            selected={props.value === option.value}
            disabled={option.disabled}
            onClick={() => props.onChange(option.value)}
          >
            {option.label}
          </Button>
        )}
      </For>
    </div>
  );
}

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
        <span role="status" class="text-small text-question">
          This browser is not paired with Calin, so it cannot change settings.
        </span>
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

export type Column = { head: string; width: string };

/**
 * Rows of cells: a table on the desk, and on a phone one block per row (first cell as its title,
 * the others under it, each named by its column). `last` is the cell with the row's action.
 */
export function Table<T>(props: {
  label: string;
  columns: readonly Column[];
  rows: readonly T[];
  cells: (row: T) => JSX.Element[];
}) {
  const { desk } = useContext(FormFactorContext);
  const template = () => props.columns.map((column) => column.width).join(" ");
  return (
    <Show when={props.rows.length > 0}>
      <Card>
        <div role="table" aria-label={props.label}>
          <Show when={desk()}>
            <GridRow columns={template()} head>
              <For each={props.columns}>{(column) => <Cell head>{column.head}</Cell>}</For>
            </GridRow>
          </Show>
          <For each={props.rows}>
            {(row) => (
              <Show
                when={desk()}
                fallback={
                  <div role="row" class="flex flex-col gap-1 border-t border-line px-4 py-3">
                    <For each={props.cells(row)}>
                      {(cell, index) => (
                        <div
                          role="cell"
                          class={index() === 0 ? "font-medium" : "text-small text-muted"}
                        >
                          {cell}
                        </div>
                      )}
                    </For>
                  </div>
                }
              >
                <GridRow columns={template()}>
                  <For each={props.cells(row)}>{(cell) => <Cell>{cell}</Cell>}</For>
                </GridRow>
              </Show>
            )}
          </For>
        </div>
      </Card>
    </Show>
  );
}
