// The filters of the Usage page: the period, then chips for the values of each dimension that
// exist in the range. Filters add up: a task has to match every dimension that has a chip on,
// and one of that dimension's chips.
import type { UsageOption } from "@calin/client/gen/UsageOption";
import type { UsageOptions } from "@calin/client/gen/UsageOptions";
import { For, Show } from "solid-js";
import { FILTERS, type UsageFilter, type UsagePeriod, type UsageView } from "../../app/address";
import { ariaBool } from "../../ui/aria";
import { Button } from "../../ui/Button";
import { Card, Choice, Field } from "../../ui/Form";
import { Icon } from "../../ui/Icon";

const PERIODS: readonly { value: UsagePeriod; label: string }[] = [
  { value: "today", label: "Today" },
  { value: "7", label: "7 days" },
  { value: "30", label: "30 days" },
  { value: "90", label: "90 days" },
  { value: "all", label: "All" },
];

const TITLES: Readonly<Record<UsageFilter, string>> = {
  repo: "Repo",
  runner: "Runner",
  model: "Model",
  role: "Role",
};

/** The options of a dimension, with any chip that is on but no longer offered kept in the list. */
function offered(options: readonly UsageOption[], chosen: readonly string[]): UsageOption[] {
  const known = new Set(options.map((option) => option.value));
  return [
    ...options,
    ...chosen.filter((value) => !known.has(value)).map((value) => ({ value, label: value })),
  ];
}

/** A value kept or not: on, it shows a check mark and a cross, and one click takes it off. */
function FilterChip(props: { label: string; on: boolean; onToggle: () => void }) {
  return (
    <button
      type="button"
      aria-pressed={ariaBool(props.on)}
      onClick={() => props.onToggle()}
      class={[
        "inline-flex min-h-11 items-center gap-1 rounded-chip border px-3 text-label desk:min-h-0 desk:px-2 desk:py-0.5",
        props.on
          ? "border-accent bg-accent-soft text-accent"
          : "border-line text-muted hover:bg-selected hover:text-text",
      ]}
    >
      <Show when={props.on}>
        <Icon name="copied" size={14} />
      </Show>
      <span class="min-w-0 break-words">{props.label}</span>
      <Show when={props.on}>
        <Icon name="close" size={14} />
      </Show>
    </button>
  );
}

export function UsageFilters(props: {
  view: UsageView;
  options: UsageOptions | undefined;
  onChange: (patch: Partial<UsageView>) => void;
}) {
  const active = () => FILTERS.some((filter) => props.view[filter].length > 0);
  const toggle = (filter: UsageFilter, value: string) => {
    const now = props.view[filter];
    props.onChange({
      [filter]: now.includes(value) ? now.filter((one) => one !== value) : [...now, value],
    });
  };
  const options = (filter: UsageFilter): UsageOption[] => {
    const all = props.options;
    const found = { repo: all?.repos, runner: all?.runners, model: all?.models, role: all?.roles };
    return offered(found[filter] ?? [], props.view[filter]);
  };
  return (
    <Card title="Filter">
      <Field label="Period">
        <Choice
          label="Period"
          value={props.view.period}
          options={PERIODS}
          onChange={(period) => props.onChange({ period })}
        />
      </Field>
      <For each={FILTERS}>
        {(filter) => (
          <Field label={TITLES[filter]}>
            <div role="group" aria-label={TITLES[filter]} class="flex flex-wrap gap-2">
              <For
                each={options(filter)}
                fallback={<span class="text-small text-muted">None used in this period</span>}
              >
                {(option) => (
                  <FilterChip
                    label={option.label}
                    on={props.view[filter].includes(option.value)}
                    onToggle={() => toggle(filter, option.value)}
                  />
                )}
              </For>
            </div>
          </Field>
        )}
      </For>
      <Show when={active()}>
        <div class="flex border-t border-line p-4">
          <Button
            size="small"
            onClick={() => props.onChange({ repo: [], runner: [], model: [], role: [] })}
          >
            Clear filters
          </Button>
        </div>
      </Show>
    </Card>
  );
}
