import { ariaBool } from "./aria";
import type { JSX } from "@solidjs/web";
import { For, Show } from "solid-js";
import { Icon } from "./Icon";
import type { IconName } from "./icons";
import { Tooltip } from "./Tooltip";

export type TabItem = {
  id: string;
  /** The tab's text, or its accessible name when it shows an icon only. */
  label: string;
  /** Shown instead of the label: the tab is then an icon with a tooltip. */
  icon?: IconName;
  /** The icon tab's tooltip when it says more than the label ("Changes · ALT C"). */
  tooltip?: string;
  /** The address the tab opens: the open tab lives in the URL. */
  href?: string;
  /** After the label or icon: a count, coloured line counts. */
  extra?: JSX.Element;
};

export type TabsProps = {
  /** What the row of tabs is, for screen readers ("Task tools"). */
  label: string;
  items: readonly TabItem[];
  selected: string;
  onSelect?: (id: string) => void;
  /** Tabs share the width equally (the phone's task tabs). */
  stretch?: boolean;
  class?: string;
};

/** Moves focus along the row with the arrow keys, Home and End, as a tablist does. */
function moveFocus(event: KeyboardEvent): void {
  const keys: Record<string, number> = { ArrowRight: 1, ArrowLeft: -1 };
  const list = (event.currentTarget as HTMLElement).querySelectorAll<HTMLElement>('[role="tab"]');
  const tabs = [...list];
  const at = tabs.indexOf(document.activeElement as HTMLElement);
  if (at < 0) return;
  let next: number | undefined;
  if (event.key in keys) next = (at + keys[event.key] + tabs.length) % tabs.length;
  if (event.key === "Home") next = 0;
  if (event.key === "End") next = tabs.length - 1;
  if (next === undefined) return;
  event.preventDefault();
  tabs[next].focus();
}

/** A row of text tabs or icon tabs (with tooltips); the open one is underlined in the accent. */
export function Tabs(props: TabsProps) {
  return (
    <div
      role="tablist"
      aria-label={props.label}
      class={["flex flex-wrap", props.class]}
      onKeyDown={moveFocus}
    >
      <For each={props.items}>
        {(item) => {
          const on = () => item.id === props.selected;
          const classes = () => [
            "flex min-h-11 items-center justify-center gap-2 whitespace-nowrap px-3 py-2 desk:min-h-0",
            { "flex-1": props.stretch === true },
            on()
              ? "text-text shadow-[inset_0_-2px_0_var(--c-accent)]"
              : "text-muted hover:text-text",
          ];
          const body = () => (
            <>
              <Show when={item.icon} fallback={<span>{item.label}</span>}>
                {(icon) => <Icon name={icon()} size={16} />}
              </Show>
              {item.extra}
            </>
          );
          const tab = () => (
            <Show
              when={item.href}
              fallback={
                <button
                  type="button"
                  role="tab"
                  class={classes()}
                  aria-selected={ariaBool(on())}
                  aria-label={item.icon === undefined ? undefined : item.label}
                  tabindex={on() ? 0 : -1}
                  onClick={() => props.onSelect?.(item.id)}
                >
                  {body()}
                </button>
              }
            >
              {(href) => (
                <a
                  href={href()}
                  role="tab"
                  class={classes()}
                  aria-selected={ariaBool(on())}
                  aria-label={item.icon === undefined ? undefined : item.label}
                  tabindex={on() ? 0 : -1}
                  onClick={() => props.onSelect?.(item.id)}
                >
                  {body()}
                </a>
              )}
            </Show>
          );
          return (
            <Show when={item.icon !== undefined} fallback={tab()}>
              <Tooltip text={item.tooltip ?? item.label}>{tab()}</Tooltip>
            </Show>
          );
        }}
      </For>
    </div>
  );
}
