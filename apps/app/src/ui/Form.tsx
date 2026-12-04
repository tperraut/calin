// The parts of a page made of cards of fields (New task, Set up, Archived): a title, cards with
// a titled bar, a field with its name on the left, and a row of choices as buttons. Phone first:
// a field stacks its name above its control; from the desk it puts them side by side.
import type { JSX } from "@solidjs/web";
import { For, Show } from "solid-js";
import { Button } from "./Button";

/** A page, as wide as its content needs and no wider: its title (the phone's top bar names the page, so only the desk shows it) and a line under it. */
export function Page(props: {
  title: string;
  lead?: string;
  actions?: JSX.Element;
  /** 960 px at most (default); `narrow` is a form's 880 px, `full` the whole centre (a table). */
  width?: "narrow" | "full";
  children: JSX.Element;
}) {
  return (
    <div
      class={[
        "flex w-full flex-col gap-4 p-4 desk:p-6",
        props.width === "narrow"
          ? "max-w-220"
          : props.width === "full"
            ? "max-w-none"
            : "max-w-240",
      ]}
    >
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
