// The table under the chart: one row per group, sortable. Grouped by task, a row unfolds to the
// roles of the task and each role to its agents, read from the server when it is opened.
import type { UsageQuery } from "@calin/client/api/http";
import type { TaskMetrics } from "@calin/client/gen/TaskMetrics";
import type { UsageAnalytics } from "@calin/client/gen/UsageAnalytics";
import type { UsageBucket } from "@calin/client/gen/UsageBucket";
import type { UsageRow } from "@calin/client/gen/UsageRow";
import type { UsageSession } from "@calin/client/gen/UsageSession";
import type { UsageTotals } from "@calin/client/gen/UsageTotals";
import {
  createEffect,
  createMemo,
  createSignal,
  For,
  Show,
  useContext,
  type Accessor,
} from "solid-js";
import { taskHref, type UsageView } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { estimatedCost, formatPercent } from "../../app/usage";
import { ariaBool } from "../../ui/aria";
import { Icon } from "../../ui/Icon";
import type { GridColumn } from "../../ui/Grid";
import type { SortKeys } from "../../ui/sort";
import { runnerLabel } from "../../model/choices";
import { Table } from "./controls";
import { TaskSummary } from "./TaskComparison";
import { dateLabel, formatTokens } from "./usageModel";

const COLUMNS: readonly GridColumn[] = [
  { head: "Name", width: "fluid", sortable: true },
  { head: "Cost", width: 96, sortable: true },
  { head: "Share", width: 112, sortable: true },
  { head: "Tokens in", width: 96, sortable: true },
  { head: "Tokens out", width: 96, sortable: true },
  { head: "Tasks", width: 72, sortable: true },
];

const roleName = (role: string) => (role === "" ? "No role" : role);
const costLabel = (usd: number | undefined) =>
  usd === undefined ? "Cost unknown" : estimatedCost(usd);

/** The tokens of a row or agent, in and out, in one line. */
function Tokens(props: { totals: UsageTotals }) {
  return (
    <span class="text-muted">
      {formatTokens(props.totals.tokens_in)} in · {formatTokens(props.totals.tokens_out)} out
    </span>
  );
}

/** One role of a task and its agents; closed until asked for. */
function RoleSection(props: { role: UsageSession["roles"][number]; costAvailable: boolean }) {
  const cost = (usd: number) => costLabel(props.costAvailable ? usd : undefined);
  const [open, setOpen] = createSignal(false);
  return (
    <li class="flex flex-col">
      <button
        type="button"
        aria-expanded={ariaBool(open())}
        class="flex min-h-11 w-full flex-wrap items-center gap-x-3 gap-y-1 py-1 desk:min-h-0"
        onClick={() => setOpen(!open())}
      >
        <Icon name={open() ? "unfolded" : "folded"} />
        <span class="min-w-0 flex-1 font-medium">{roleName(props.role.role)}</span>
        <span>{cost(props.role.totals.cost_usd)}</span>
        <Tokens totals={props.role.totals} />
      </button>
      <Show when={open()}>
        <ul aria-label={`Agents of ${roleName(props.role.role)}`} class="m-0 list-none p-0 pl-6">
          <For each={props.role.agents}>
            {(agent) => (
              <li class="flex flex-wrap items-baseline gap-x-3 gap-y-1 border-t border-divider py-2">
                <span class="min-w-0 flex-1">
                  {agent.session_title}
                  <span class="text-muted">
                    {" "}
                    · {agent.agent_role} · {runnerLabel(agent.runner)}
                    {agent.model === null ? "" : ` · ${agent.model}`}
                  </span>
                </span>
                <span>{cost(agent.totals.cost_usd)}</span>
                <Tokens totals={agent.totals} />
              </li>
            )}
          </For>
        </ul>
      </Show>
    </li>
  );
}

/** What unfolds under a task: its roles in the range and filters of the page. */
function TaskDetail(props: {
  id: string;
  query: Accessor<UsageQuery>;
  metrics?: TaskMetrics;
  costAvailable: boolean;
}) {
  const { api } = useContext(AppDataContext);
  const [detail, setDetail] = createSignal<UsageSession | undefined>();
  const [problem, setProblem] = createSignal<string | undefined>();
  let generation = 0;
  createEffect(props.query, (query) => {
    const mine = ++generation;
    setProblem(undefined);
    api.getUsageSession(props.id, query).then(
      (found) => mine === generation && setDetail(found),
      (error: unknown) => mine === generation && setProblem(messageOf(error)),
    );
  });
  return (
    <div role="row" class="border-t border-line bg-panel px-4 py-3">
      <div role="cell" class="flex flex-col gap-2">
        <Show when={props.metrics}>{(metrics) => <TaskSummary metrics={metrics()} />}</Show>
        <Show when={problem()}>
          {(why) => (
            <p role="alert" class="m-0 text-error">
              The task's usage could not be read: {why()}
            </p>
          )}
        </Show>
        <Show when={detail()} fallback={<p class="m-0 text-muted">Reading the roles…</p>}>
          {(found) => (
            <>
              <ul aria-label="Roles" class="m-0 flex list-none flex-col p-0">
                <For each={found().roles}>
                  {(role) => <RoleSection role={role} costAvailable={props.costAvailable} />}
                </For>
              </ul>
              <p class="m-0 text-small text-muted">
                A subagent's use is counted in the agent that ran it.
              </p>
            </>
          )}
        </Show>
      </div>
    </div>
  );
}

export function UsageBreakdown(props: {
  rows: readonly UsageRow[];
  analytics?: UsageAnalytics;
  cost: number | undefined;
  view: UsageView;
  bucket: UsageBucket;
  /** The page's request without a grouping, for the detail of a task. */
  query: Accessor<UsageQuery>;
}) {
  const [open, setOpen] = createSignal<ReadonlySet<string>>(new Set());
  const toggle = (id: string) =>
    setOpen((now) => {
      const next = new Set(now);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  const tasks = createMemo(
    () => new Map(props.analytics?.tasks.map((task) => [task.id, task.metrics])),
  );
  const metrics = (row: UsageRow) =>
    props.view.by === "session" ? tasks().get(row.key) : undefined;
  const cost = (row: UsageRow) => {
    const task = metrics(row);
    if (task !== undefined) return task.cost_usd;
    return props.cost === undefined ? undefined : row.totals.cost_usd;
  };
  const share = (row: UsageRow) => {
    const usd = cost(row);
    if (props.cost === undefined || usd === undefined) return undefined;
    return props.cost > 0 ? usd / props.cost : 0;
  };
  const shareLabel = (row: UsageRow) => {
    const value = share(row);
    return value === undefined ? undefined : formatPercent(value);
  };
  const name = (row: UsageRow) =>
    props.view.by === "day" ? dateLabel(row.key, props.bucket, true) : row.label;
  const keys: SortKeys<UsageRow> = {
    Name: (row) => (props.view.by === "day" ? row.key : row.label),
    Cost: cost,
    Share: share,
    "Tokens in": (row) => row.totals.tokens_in,
    "Tokens out": (row) => row.totals.tokens_out,
    Tasks: (row) => row.totals.sessions,
  };
  // The server's order is the default (cost; days oldest first); a day table reads newest first.
  const given = createMemo(() =>
    props.view.by === "day" ? [...props.rows].reverse() : [...props.rows],
  );
  return (
    <Table
      label="Usage"
      columns={COLUMNS}
      rows={given()}
      keys={keys}
      // Functions, so what depends on the grouping is read where it is shown.
      cells={(row) => ({
        Name: () =>
          props.view.by === "session" ? (
            <span class="flex min-w-0 items-center gap-1">
              <button
                type="button"
                aria-expanded={ariaBool(open().has(row.key))}
                aria-label={`Roles of ${row.label}`}
                class="-ml-1 flex size-11 flex-none items-center justify-center rounded-small hover:bg-selected desk:size-6"
                onClick={() => toggle(row.key)}
              >
                <Icon name={open().has(row.key) ? "unfolded" : "folded"} />
              </button>
              <a class="min-w-0 break-words" href={taskHref(row.key)}>
                {row.label}
              </a>
            </span>
          ) : (
            <span>{name(row)}</span>
          ),
        Cost: <span>{costLabel(cost(row))}</span>,
        Share: (
          <Show
            when={shareLabel(row)}
            fallback={<span class="hidden text-muted desk:inline">—</span>}
          >
            {(percent) => (
              <span class="flex items-center gap-2">
                <span class="h-2 w-16 flex-none overflow-hidden rounded-small bg-selected desk:w-12">
                  <span class="block h-full bg-accent" style={{ width: percent() }} />
                </span>
                <span class="text-muted">{percent()}</span>
              </span>
            )}
          </Show>
        ),
        "Tokens in": <span>{formatTokens(row.totals.tokens_in)} in</span>,
        "Tokens out": <span>{formatTokens(row.totals.tokens_out)} out</span>,
        Tasks: (
          <span>
            {row.totals.sessions} {row.totals.sessions === 1 ? "task" : "tasks"}
          </span>
        ),
      })}
      below={(row) => (
        <Show when={props.view.by === "session" && open().has(row.key)}>
          <TaskDetail
            id={row.key}
            query={props.query}
            metrics={metrics(row)}
            costAvailable={cost(row) !== undefined}
          />
        </Show>
      )}
    />
  );
}
