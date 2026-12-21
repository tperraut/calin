// Settings, Usage: what the status bar summarises. Three figures, the plan's limit windows with
// their reset times, then the use over a period: filtered (they add up), grouped (one at a time),
// drawn per day and listed (docs/guide.md, "Usage and plan limits"). The view lives in the
// address, so a reload or a shared link shows the same page. The cost is what the agent CLI
// reports: an estimate on a subscription, not a bill.
import { useNavigate } from "@solidjs/router";
import type { UsageQuery } from "@calin/client/api/http";
import type { RunnerLimits } from "@calin/client/gen/RunnerLimits";
import type { Usage } from "@calin/client/gen/Usage";
import type { UsageBy } from "@calin/client/gen/UsageBy";
import { createEffect, createMemo, createSignal, For, onSettled, Show, useContext } from "solid-js";
import { DEFAULT_USAGE_VIEW, href, type UsageView } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { estimatedCost, formatPercent, periodCost } from "../../app/usage";
import { useAddress } from "../../app/useAddress";
import { runnerLabel } from "../../model/choices";
import { Card, Page } from "../../ui/Form";
import { ProgressRing } from "../../ui/ProgressRing";
import { ProviderIcon } from "../../ui/ProviderIcon";
import { Segmented } from "../../ui/Segmented";
import { Note } from "./controls";
import { resetsIn, windowLabel } from "./model";
import { TaskComparison } from "./TaskComparison";
import { UsageBreakdown } from "./UsageBreakdown";
import { UsageChart } from "./UsageChart";
import { UsageFilters } from "./UsageFilters";
import { BUCKET_NOUN, change, formatTokens, usageQuery } from "./usageModel";

const GROUPS: readonly { value: UsageBy; label: string }[] = [
  { value: "day", label: "Day" },
  { value: "session", label: "Task" },
  { value: "repo", label: "Repo" },
  { value: "runner", label: "Runner" },
  { value: "model", label: "Model" },
  { value: "role", label: "Role" },
];
const PERIOD_NAME = {
  today: "Today",
  "7": "Last 7 days",
  "30": "Last 30 days",
  "90": "Last 90 days",
  all: "Since the first record",
} as const;

function Limits(props: { limits: readonly RunnerLimits[] }) {
  return (
    <Card title="Plan limits">
      <Show
        when={props.limits.some((runner) => runner.windows.length > 0)}
        fallback={
          <Note>
            No runner has reported a limit yet. Calin asks each agent CLI for its limits when the
            server starts, and again every few minutes. A CLI that is signed out or uses an API key
            has none to give.
          </Note>
        }
      >
        <For each={props.limits}>
          {(runner) => (
            <For each={runner.windows}>
              {(window) => (
                <div class="flex flex-wrap items-center gap-x-3 border-t border-line px-4 py-3 first:border-t-0">
                  <ProviderIcon runner={runner.runner} />
                  <ProgressRing
                    value={window.used}
                    refused={window.refused}
                    label={`${runnerLabel(runner.runner)} ${windowLabel(window.name)}: ${formatPercent(window.used)} used`}
                  />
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

/** One figure: a small title, the number, and a line under it. */
function Figure(props: { title: string; value: string; note: string }) {
  return (
    <section
      aria-label={props.title}
      class="flex min-w-0 flex-col gap-1 rounded-box border border-line bg-card p-3 last:odd:col-span-2 desk:p-4 desk:last:odd:col-span-1"
    >
      <div class="text-caption uppercase text-muted">{props.title}</div>
      <div class="text-heading font-semibold">{props.value}</div>
      <div class="min-h-4 text-small text-muted">{props.note}</div>
    </section>
  );
}

/** `/settings/usage`. */
export function UsagePage() {
  const { api, usage: summary } = useContext(AppDataContext);
  const navigate = useNavigate();
  const address = useAddress();
  const [usage, setUsage] = createSignal<Usage | undefined>();
  const [limits, setLimits] = createSignal<readonly RunnerLimits[]>([]);
  const [problem, setProblem] = createSignal<string | undefined>();

  const view = createMemo((): UsageView => {
    const here = address();
    return here.view === "settings" && here.usage !== undefined ? here.usage : DEFAULT_USAGE_VIEW;
  });
  /** Changes the view by changing the address; the request follows from the address. */
  const go = (patch: Partial<UsageView>) =>
    navigate(href({ view: "settings", page: "usage", usage: { ...view(), ...patch } }));

  // What the request depends on, as text: a change of measure does not ask again.
  const wanted = createMemo(() => JSON.stringify(usageQuery(view(), new Date())));
  const query = createMemo((): UsageQuery => JSON.parse(wanted()));
  let generation = 0;
  createEffect(wanted, (asked) => {
    const mine = ++generation;
    setProblem(undefined);
    api.getUsage(JSON.parse(asked) as UsageQuery).then(
      (found) => mine === generation && setUsage(found),
      (error: unknown) => mine === generation && setProblem(messageOf(error)),
    );
  });
  onSettled(() => {
    api.getUsageLimits().then(setLimits, () => undefined);
  });

  const bucket = () => usage()?.series?.bucket ?? "day";
  const periodNote = () => {
    const totals = usage()?.totals;
    return totals === undefined
      ? PERIOD_NAME[view().period]
      : `${PERIOD_NAME[view().period]} · ${formatTokens(totals.tokens_in)} in · ${formatTokens(totals.tokens_out)} out · ${totals.sessions} ${totals.sessions === 1 ? "task" : "tasks"}`;
  };
  const cost = () => periodCost(usage());
  const previous = () => {
    const report = usage();
    return report?.analytics === undefined
      ? report?.previous?.cost_usd
      : report.analytics.previous?.cost_usd;
  };
  const delta = () => change(cost(), previous());
  return (
    <Page
      title="Usage"
      lead="Codex estimates use OpenAI API rates from models.dev. Your subscription charge may differ. Some providers report zero when pricing is unavailable. Calin shows an unknown cost for missing prices or counter resets."
    >
      <div class="grid grid-cols-2 gap-3 desk:gap-4 desk:grid-cols-[repeat(auto-fit,minmax(200px,1fr))]">
        <Figure title="Today" value={estimatedCost(summary.todayCost())} note="All tasks" />
        <Figure
          title="This period"
          value={usage() === undefined ? "—" : estimatedCost(cost())}
          note={periodNote()}
        />
        <Show when={view().period !== "all"}>
          <Figure
            title="Change"
            value={delta() === undefined ? "—" : `${delta()?.up ? "↑" : "↓"} ${delta()?.percent}%`}
            note={
              previous() === undefined
                ? "Previous cost unknown"
                : `Previous cost ${estimatedCost(previous())}`
            }
          />
        </Show>
      </div>
      <Limits limits={limits()} />
      <UsageFilters view={view()} options={usage()?.options} onChange={go} />
      <Show when={usage()?.analytics}>
        {(analytics) => <TaskComparison analytics={analytics()} />}
      </Show>
      <div class="flex flex-wrap items-center gap-x-4 gap-y-2">
        <span class="text-caption uppercase text-muted">Group by</span>
        <Segmented
          label="Group by"
          value={view().by}
          options={GROUPS}
          onChange={(by) => go({ by })}
        />
      </div>
      <Show when={problem()}>
        {(why) => (
          <p role="alert" class="m-0 text-error">
            The usage could not be read: {why()}
          </p>
        )}
      </Show>
      <Show when={usage()} fallback={<p class="m-0 text-muted">Reading the usage…</p>}>
        {(shown) => (
          <>
            <Card>
              <Show
                when={shown().series !== undefined && shown().totals.sessions > 0}
                fallback={<Note>Nothing used in this period.</Note>}
              >
                <UsageChart
                  series={shown().series!}
                  costAvailable={cost() !== undefined}
                  counterResets={shown().analytics?.current.counter_resets ?? 0}
                  measure={cost() === undefined ? "tokens" : view().measure}
                  onMeasure={(measure) => go({ measure })}
                  noun={BUCKET_NOUN[bucket()]}
                />
              </Show>
            </Card>
            <UsageBreakdown
              analytics={shown().analytics}
              rows={shown().rows}
              cost={cost()}
              view={view()}
              bucket={bucket()}
              query={query}
            />
          </>
        )}
      </Show>
    </Page>
  );
}
