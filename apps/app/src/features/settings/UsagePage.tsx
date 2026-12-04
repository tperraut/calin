// Settings, Usage: what the status bar summarises. Cost and tokens over 7, 30 or 90 days, split
// by day, task, repo, runner or model, and the plan's limit windows with their reset times
// (docs/guide.md, "Usage and plan limits"). The cost is what the agent CLI reports: an estimate
// on a subscription, not a bill.
import type { RunnerLimits } from "@calin/client/gen/RunnerLimits";
import type { Usage } from "@calin/client/gen/Usage";
import type { UsageBy } from "@calin/client/gen/UsageBy";
import { createMemo, createSignal, For, onSettled, Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { formatCost, formatPercent } from "../../app/usage";
import { agoOf } from "../github/model";
import { runnerLabel } from "../../model/choices";
import { Card, Choice, Page } from "../../ui/Form";
import { Note, Table } from "./controls";
import { resetsIn, windowLabel } from "./model";

const DAY = 24 * 60 * 60 * 1000;
const PERIODS = [
  { value: "7", label: "7 days" },
  { value: "30", label: "30 days" },
  { value: "90", label: "90 days" },
] as const;
const SPLITS: readonly { value: UsageBy; label: string }[] = [
  { value: "day", label: "By day" },
  { value: "session", label: "By task" },
  { value: "repo", label: "By repo" },
  { value: "runner", label: "By runner" },
  { value: "model", label: "By model" },
];

const tokens = (count: number): string =>
  count >= 1_000_000
    ? `${(count / 1_000_000).toFixed(1)}M`
    : count >= 1000
      ? `${Math.round(count / 1000)}k`
      : String(count);

function Limits(props: { limits: readonly RunnerLimits[] }) {
  return (
    <Card title="Plan limits">
      <Show
        when={props.limits.some((runner) => runner.windows.length > 0)}
        fallback={
          <Note>
            No runner has reported a limit yet. Limits are known only after an agent has run since
            the server started.
          </Note>
        }
      >
        <For each={props.limits}>
          {(runner) => (
            <For each={runner.windows}>
              {(window) => (
                <div class="flex flex-wrap items-baseline gap-x-3 border-t border-line px-4 py-3 first:border-t-0">
                  <span class="min-w-0 flex-1">
                    {runnerLabel(runner.runner)} · {windowLabel(window.name)}
                  </span>
                  <span class={window.refused ? "text-error" : undefined}>
                    {formatPercent(window.used)} used
                  </span>
                  <span class="text-small text-muted">{resetsIn(window.resets_at)}</span>
                </div>
              )}
            </For>
          )}
        </For>
      </Show>
    </Card>
  );
}

/** `/settings/usage`. */
export function UsagePage() {
  const { api, usage: summary } = useContext(AppDataContext);
  const [days, setDays] = createSignal<string>("7");
  const [by, setBy] = createSignal<UsageBy>("day");
  const [usage, setUsage] = createSignal<Usage | undefined>();
  const [limits, setLimits] = createSignal<readonly RunnerLimits[]>([]);
  const [problem, setProblem] = createSignal<string | undefined>();
  const load = () => {
    setProblem(undefined);
    api
      .getUsage({ from: Date.now() - Number(days()) * DAY, by: by() })
      .then(setUsage, (error: unknown) => setProblem(messageOf(error)));
  };
  onSettled(() => {
    load();
    api.getUsageLimits().then(setLimits, () => undefined);
  });
  const rows = createMemo(() => usage()?.rows ?? []);
  return (
    <Page
      title="Usage"
      lead="Today's cost and the plan's limits, as the status bar shows them, and the days behind them. Costs are estimates from the agent CLIs, not a bill."
    >
      <Show when={summary.todayCost() !== undefined}>
        <p class="m-0">Today: ≈ {formatCost(summary.todayCost() ?? 0)}</p>
      </Show>
      <Limits limits={limits()} />
      <div class="flex flex-wrap gap-3">
        <Choice
          label="Period"
          value={days()}
          options={PERIODS}
          onChange={(value) => {
            setDays(value);
            load();
          }}
        />
        <Choice
          label="Split"
          value={by()}
          options={SPLITS}
          onChange={(value) => {
            setBy(value);
            load();
          }}
        />
      </div>
      <Show when={problem()}>
        {(why) => (
          <p role="alert" class="m-0 text-error">
            The usage could not be read: {why()}
          </p>
        )}
      </Show>
      <Show when={usage()}>
        {(shown) => (
          <>
            <p class="m-0">
              {days()} days: ≈ {formatCost(shown().totals.cost_usd)} ·{" "}
              {tokens(shown().totals.tokens_in)} in · {tokens(shown().totals.tokens_out)} out ·{" "}
              {shown().totals.sessions} tasks
              <span class="text-muted"> (since {agoOf(shown().from)})</span>
            </p>
            <Table
              label="Usage"
              columns={[
                { head: "Name", width: "minmax(0,1fr)" },
                { head: "Cost", width: "96px" },
                { head: "Tokens in", width: "96px" },
                { head: "Tokens out", width: "96px" },
              ]}
              rows={rows()}
              cells={(row) => [
                <span>{row.label}</span>,
                <span>≈ {formatCost(row.totals.cost_usd)}</span>,
                <span>{tokens(row.totals.tokens_in)} in</span>,
                <span>{tokens(row.totals.tokens_out)} out</span>,
              ]}
            />
            <Show when={rows().length === 0}>
              <Note>Nothing used in this period.</Note>
            </Show>
          </>
        )}
      </Show>
    </Page>
  );
}
