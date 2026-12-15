import type { TaskMetrics } from "@calin/client/gen/TaskMetrics";
import type { UsageAnalytics } from "@calin/client/gen/UsageAnalytics";
import { formatDuration } from "@calin/client/words";
import { For, Show } from "solid-js";
import { estimatedCost } from "../../app/usage";
import { Card } from "../../ui/Form";

type Metric = readonly [label: string, field: keyof TaskMetrics];

const SUMMARY: Metric[] = [
  ["Tasks", "tasks"],
  ["Sessions", "sessions"],
  ["Median tokens", "median_tokens"],
  ["Median cost", "median_cost_usd"],
  ["Median duration", "median_duration_ms"],
];
const TASK: Metric[] = [
  ["Sessions", "sessions"],
  ["Duration", "median_duration_ms"],
];
const DETAILS: Metric[] = [
  ["Input tokens", "tokens_in"],
  ["Uncached input", "uncached_input"],
  ["Cache reads", "cache_read"],
  ["Cache writes", "cache_write"],
  ["Output tokens", "tokens_out"],
  ["Mean context tokens", "context_mean"],
  ["Peak context tokens", "context_peak"],
  ["Failed sessions", "failed_sessions"],
  ["Resumes", "resumes"],
  ["Counter resets", "counter_resets"],
];
const SAVED_OUTPUTS: Metric[] = [
  ["Original bytes", "tool_bytes_before"],
  ["Delivered bytes", "tool_bytes_after"],
  ["Retrievals", "retrievals"],
];
const COMPACTIONS: Metric[] = [
  ["Suggestions", "suggestions"],
  ["Requested", "accepted"],
  ["Deferred", "deferred"],
  ["Declined", "declined"],
  ["Completed", "completed"],
  ["Failed compactions", "failed_compactions"],
  ["Provider-initiated", "observed"],
];

const numbers = new Intl.NumberFormat("en-US", { maximumFractionDigits: 1 });
function display(metrics: TaskMetrics, field: keyof TaskMetrics) {
  const value = metrics[field];
  if (field === "median_cost_usd") return estimatedCost(value);
  if (value === undefined) return "—";
  return field === "median_duration_ms" ? formatDuration(value) : numbers.format(value);
}

function Metrics(props: {
  rows: Metric[];
  current: TaskMetrics;
  previous?: TaskMetrics;
  label: string;
}) {
  return (
    <table
      aria-label={props.label}
      class="w-full table-fixed text-right text-small tabular-nums [overflow-wrap:anywhere]"
    >
      <thead class="text-muted">
        <tr>
          <th scope="col" class="w-2/5 py-2 text-left font-medium">
            {props.label}
          </th>
          <th scope="col" class="py-2 font-medium">
            This period
          </th>
          <Show when={props.previous}>
            <th scope="col" class="py-2 font-medium">
              Previous
            </th>
          </Show>
        </tr>
      </thead>
      <tbody>
        <For each={props.rows}>
          {([label, field]) => (
            <tr class="border-t border-divider">
              <th scope="row" class="py-1 text-left font-normal text-muted">
                {label}
              </th>
              <td class="py-1 font-medium">{display(props.current, field)}</td>
              <Show when={props.previous}>
                {(previous) => <td class="py-1 text-muted">{display(previous(), field)}</td>}
              </Show>
            </tr>
          )}
        </For>
      </tbody>
    </table>
  );
}

function MoreMetrics(props: { current: TaskMetrics; previous?: TaskMetrics }) {
  return (
    <details class="border-t border-line">
      <summary class="min-h-11 cursor-pointer py-3 text-small text-accent desk:min-h-0 desk:py-2">
        Tokens, tools and outcomes
      </summary>
      <Metrics
        rows={DETAILS}
        current={props.current}
        previous={props.previous}
        label="Usage details"
      />
      <p class="my-2 text-small text-muted">A dash means the measurement is unavailable.</p>
      <Metrics
        rows={SAVED_OUTPUTS}
        current={props.current}
        previous={props.previous}
        label="Saved outputs"
      />
      <p class="my-2 text-small text-muted">
        Totals include only saved outputs with both sizes measured in bytes. Retrievals count
        successful Read calls on tracked files in the same process.
      </p>
      <Metrics
        rows={COMPACTIONS}
        current={props.current}
        previous={props.previous}
        label="Compactions"
      />
      <p class="my-2 text-small text-muted">
        Requested counts compactions the planner asked for. The provider can also start a compaction
        on its own.
      </p>
    </details>
  );
}

export function TaskComparison(props: { analytics: UsageAnalytics }) {
  return (
    <Card title="Task comparison">
      <div class="px-4">
        <Metrics
          rows={SUMMARY}
          current={props.analytics.current}
          previous={props.analytics.previous}
          label="Metric"
        />
        <p class="my-2 text-small text-muted">
          Each task includes matching child sessions. Duration covers the whole task. Group by Task
          to inspect individual results.
        </p>
        <MoreMetrics current={props.analytics.current} previous={props.analytics.previous} />
      </div>
    </Card>
  );
}

export function TaskSummary(props: { metrics: TaskMetrics }) {
  return (
    <div>
      <Metrics rows={TASK} current={props.metrics} label="Task" />
      <MoreMetrics current={props.metrics} />
    </div>
  );
}
