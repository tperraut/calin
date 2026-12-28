// The parts of a page made of cards of fields (New task, Set up, Archived): a title, cards with
// a titled bar, a field with its name on the left, and a row of choices as buttons. Phone first:
// a field stacks its name above its control; from the desk it puts them side by side.
import type { JSX } from "@solidjs/web";
import { createSignal, For, Show } from "solid-js";
import { ariaBool } from "./aria";
import { Button } from "./Button";
import { FoldArrow } from "./Section";

/** A page that fills the whole centre, at any window size: its title (the phone's top bar names the page, so only the desk shows it) and a line under it. */
export function Page(props: {
  title: string;
  lead?: string;
  actions?: JSX.Element;
  children: JSX.Element;
}) {
  return (
    <div class="flex w-full flex-col gap-4 p-4 desk:p-6">
      <div class="flex flex-wrap items-center gap-3">
        <h1 class="m-0 hidden min-w-0 flex-1 text-heading font-semibold desk:block">
          {props.title}
        </h1>
        {props.actions}
      </div>
      {/* A line of prose keeps a reading width; everything else fills the page. */}
      <Show when={props.lead}>{(lead) => <p class="m-0 max-w-prose text-muted">{lead()}</p>}</Show>
      {props.children}
    </div>
  );
}

/** A card, with a titled bar when it has a title. */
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

/** One field: its name and what it is for on the left (above, on a phone), its control on the right. */
export function Field(props: { label: string; hint?: string; children: JSX.Element }) {
  return (
    <div class="flex flex-col gap-2 border-t border-line p-4 first:border-t-0 desk:flex-row desk:gap-6">
      <div class="min-w-0 desk:w-60 desk:flex-none">
        <div class="font-medium">{props.label}</div>
        <Show when={props.hint}>{(hint) => <div class="text-small text-muted">{hint()}</div>}</Show>
      </div>
      <div class="flex min-w-0 flex-1 flex-col gap-2">{props.children}</div>
    </div>
  );
}

type ChoiceOption<T extends string> = {
  value: T;
  label: string;
  disabled?: boolean;
  /** Waits behind an "N more" button, unless it is the chosen one. */
  folded?: boolean;
};

export function Choice<T extends string>(props: {
  label: string;
  options: readonly ChoiceOption<T>[];
  value: T | undefined;
  onChange: (value: T) => void;
  /** Exactly one is chosen: a `radiogroup` of radios, not a group of toggles. */
  radio?: boolean;
  wrap?: boolean;
  size?: "normal" | "small";
}) {
  const inView = () => props.options.filter((option) => option.folded !== true);
  const folded = () => props.options.filter((option) => option.folded === true);
  const hideable = () => folded().filter((option) => option.value !== props.value);
  const [opened, setOpened] = createSignal<string>();
  const foldKey = () => JSON.stringify(folded().map((option) => option.value));
  const open = () => opened() === foldKey();
  const buttons = (options: () => readonly ChoiceOption<T>[]) => (
    <For each={options()} keyed={(option) => option.value}>
      {(option) => (
        <Button
          radio={props.radio}
          wrap={props.wrap}
          size={props.size}
          selected={props.value === option().value}
          disabled={option().disabled}
          onClick={() => props.onChange(option().value)}
        >
          {option().label}
        </Button>
      )}
    </For>
  );
  return (
    <div
      role={props.radio === true ? "radiogroup" : "group"}
      aria-label={props.label}
      class="flex flex-wrap gap-2"
    >
      {buttons(inView)}
      <Show when={hideable().length > 0}>
        <button
          type="button"
          aria-expanded={ariaBool(open())}
          onClick={() => setOpened(open() ? undefined : foldKey())}
          class="inline-flex min-h-11 items-center gap-1 px-2 text-small text-muted hover:text-text desk:min-h-0"
        >
          {`${hideable().length} more`}
          <FoldArrow open={open()} />
        </button>
      </Show>
      {buttons(() => folded().filter((option) => open() || option.value === props.value))}
    </div>
  );
}
