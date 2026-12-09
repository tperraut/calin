// The task's Ship tool. The router imports it from here.
import type { MergeMethod } from "@calin/client/gen/MergeMethod";
import { For, Show, createEffect, createMemo, createSignal, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { FormFactorContext } from "../../app/formFactor";
import { Button } from "../../ui/Button";
import { Chip } from "../../ui/Chip";
import { CiTag } from "../../ui/CiTag";
import { Tooltip } from "../../ui/Tooltip";
import { DEPLOYMENTS_UNAVAILABLE } from "../../model/deployments";
import { OpenPullRequests } from "../changes/OpenPullRequests";
import { CiCell, Deployed, RepoName, StateChip } from "../github/Chips";
import { SendCi } from "../github/SendCi";
import { Grid, GridRow, sortChoices, type GridColumn } from "../../ui/Grid";
import { sorted, useTableSort, type SortKeys } from "../../ui/sort";
import { SortBy } from "../../ui/SortBy";
import { CHECK_ORDER, PULL_STATE_ORDER, REVIEW_ORDER, failingName } from "../github/model";
import { MergeDialog } from "../github/MergeDialog";
import { ArchiveDialog } from "../tasks/ArchiveDialog";
import { useTaskActions } from "../tasks/actions";
import { DeleteDialog } from "./Dialogs";
import {
  METHOD_LABEL,
  STEPS,
  STEP_LABEL,
  allowedMethods,
  askedOf,
  defaultMethod,
  isReviewer,
  mergeOrder,
  planOf,
  reviewLook,
  reviewerChoices,
  stepStates,
  type Plan,
  type ShipPull,
  type Step,
} from "./model";
import { SHIP_REFRESH_MS, createShip, type Ship } from "./useShip";

const COLUMNS: readonly GridColumn[] = [
  { head: "#", width: 32, sortable: true, cellClass: "font-code text-mono text-muted" },
  { head: "Repo", width: 80, sortable: true },
  { head: "Pull request", width: "fluid", sortable: true, cellClass: "flex flex-col gap-1" },
  { head: "State", width: 72, sortable: true },
  { head: "CI", width: 96, sortable: true },
  { head: "Review", width: 96, sortable: true },
  { head: "Deploy", width: 56 },
];

const TONE_COLOR: Readonly<Record<Plan["tone"], string>> = {
  info: "var(--c-accent)",
  waiting: "var(--c-state-question)",
  done: "var(--c-state-done)",
};

const STEP_COLOR = {
  done: "var(--c-state-done)",
  now: "var(--c-accent)",
  next: "var(--c-muted)",
} as const;

/** Ready, Second review, Merge, Deploy: the ones done ticked, the one the task is at in the accent. */
function Steps(props: { plan: Plan; pulls: readonly ShipPull[] }) {
  const states = () => stepStates(props.plan, props.pulls);
  const chip = (step: Step) => (
    <Chip color={STEP_COLOR[states()[step]]}>
      {states()[step] === "done" ? "✓ " : ""}
      {STEP_LABEL[step]}
    </Chip>
  );
  return (
    <div class="flex flex-wrap items-center gap-2" role="list" aria-label="Steps">
      <For each={STEPS}>
        {(step) => (
          <span role="listitem" aria-current={states()[step] === "now" ? "step" : undefined}>
            <Show when={step === "deploy"} fallback={chip(step)}>
              <Tooltip text={DEPLOYMENTS_UNAVAILABLE}>{chip(step)}</Tooltip>
            </Show>
          </span>
        )}
      </For>
    </div>
  );
}

/** A pull request with its place in the merge order, which a sort of the table does not change. */
type Placed = { one: ShipPull; position: number };

/**
 * The task's pull requests: a table on the desk, a card each on a phone. The default order is
 * the merge order; the third click on a sorted header returns to it. The Deploy column has no
 * value to sort by yet.
 */
function PullsView(props: { pulls: readonly ShipPull[]; ship: Ship }) {
  const { desk } = useContext(FormFactorContext);
  const order = useTableSort();
  const keys: SortKeys<Placed> = {
    "#": (row) => row.position,
    Repo: (row) => props.ship.repoName(row.one.pull),
    "Pull request": (row) => row.one.pull.title,
    State: (row) => PULL_STATE_ORDER.indexOf(row.one.pull.state),
    CI: (row) => CHECK_ORDER.indexOf(row.one.pull.checks),
    Review: (row) => REVIEW_ORDER.indexOf(row.one.pull.review),
  };
  const rows = () =>
    sorted(
      props.pulls.map((one, index) => ({ one, position: index + 1 })),
      order.sort(),
      keys,
    );
  const review = (one: ShipPull) => reviewLook(one);
  const ci = (one: ShipPull) => (
    <CiCell
      state={one.pull.checks}
      note={one.detail === undefined ? undefined : failingName(one.detail.checks)}
    />
  );
  return (
    <Show
      when={desk()}
      fallback={
        <>
          <Show when={sortChoices(COLUMNS)}>
            {(choices) => <SortBy choices={choices()} order={order} />}
          </Show>
          <For each={rows()}>
            {({ one, position }) => (
              <div class="flex flex-col gap-2 rounded-box border border-line bg-card px-4 py-3">
                <span class="flex items-baseline gap-2">
                  <span class="font-code text-mono text-muted">
                    {position} · {props.ship.repoName(one.pull)}
                  </span>
                  <span class="min-w-0 flex-1">{one.pull.title}</span>
                  <span class="text-small text-muted">#{one.pull.number}</span>
                </span>
                <span class="flex flex-wrap items-center gap-2">
                  <StateChip state={one.pull.state} />
                  <CiTag state={one.pull.checks} />
                  <Chip color={review(one).color}>{review(one).label}</Chip>
                </span>
                <SendCi
                  repoId={one.pull.repo_id}
                  number={one.pull.number}
                  checks={one.pull.checks}
                  wide
                />
              </div>
            )}
          </For>
        </>
      }
    >
      <Grid
        label="Pull requests in merge order"
        table="ship"
        columns={COLUMNS}
        order={order}
        fluidMin={160}
      >
        <For each={rows()}>
          {({ one, position }) => (
            <GridRow
              cells={{
                "#": () => position,
                Repo: () => <RepoName name={props.ship.repoName(one.pull)} />,
                "Pull request": () => (
                  <>
                    <span>
                      {one.pull.title} <span class="text-muted">#{one.pull.number}</span>
                    </span>
                    <SendCi
                      repoId={one.pull.repo_id}
                      number={one.pull.number}
                      checks={one.pull.checks}
                    />
                  </>
                ),
                State: () => <StateChip state={one.pull.state} />,
                CI: () => ci(one),
                Review: () => <span style={{ color: review(one).color }}>{review(one).label}</span>,
                Deploy: () => <Deployed repoId={one.pull.repo_id} number={one.pull.number} />,
              }}
            />
          )}
        </For>
      </Grid>
    </Show>
  );
}

const FIELD =
  "min-h-11 min-w-0 flex-1 rounded-box border border-line bg-transparent px-3 py-2 text-text placeholder:text-muted focus:border-accent focus:outline-none desk:min-h-0 desk:py-1";

/** The reviewer: a button for each person already named on the pull requests, or someone else. */
function ReviewerPicker(props: {
  choices: readonly string[];
  picked: string | undefined;
  typed: string;
  onPick: (login: string) => void;
  onType: (text: string) => void;
}) {
  return (
    <div class="flex w-full flex-col gap-2">
      <Show when={props.choices.length > 0}>
        <div class="flex flex-wrap gap-2" role="group" aria-label="Reviewer">
          <For each={props.choices}>
            {(login) => (
              <Button
                selected={props.typed.trim() === "" && props.picked === login}
                onClick={() => {
                  props.onType("");
                  props.onPick(login);
                }}
              >
                {login}
              </Button>
            )}
          </For>
        </div>
      </Show>
      <input
        aria-label="Another reviewer"
        placeholder="Another reviewer: login or org/team"
        autocomplete="off"
        autocapitalize="off"
        spellcheck={false}
        class={FIELD}
        value={props.typed}
        onInput={(event) => props.onType(event.currentTarget.value)}
      />
    </div>
  );
}

/** The Ship tool of `/tasks/:task/ship`: from draft to merged, one next action at a time. */
export function ShipTool(props: { task: string }) {
  const { api, sessions } = useContext(AppDataContext);
  const ship = createShip(api, () => props.task);
  const [skipReview, setSkipReview] = createSignal(false);
  const [picked, setPicked] = createSignal<string | undefined>();
  const [typed, setTyped] = createSignal("");
  const [method, setMethod] = createSignal<keyof typeof METHOD_LABEL | undefined>();
  // What the merge dialog showed when it opened: kept while it is open, though the pull requests
  // read again (merged ones leave the list to merge).
  const [batch, setBatch] = createSignal<{ pulls: ShipPull[]; method: MergeMethod } | undefined>();
  const [deleting, setDeleting] = createSignal(false);

  // Another task in the same tool: nothing of the first one stays, neither its pull requests nor
  // what the user chose for it.
  createEffect(
    () => props.task,
    (id) => {
      ship.reset();
      setSkipReview(false);
      setPicked(undefined);
      setTyped("");
      setMethod(undefined);
      setBatch(undefined);
      setDeleting(false);
      void ship.load(id);
      const timer = setInterval(() => void ship.load(id), SHIP_REFRESH_MS);
      return () => clearInterval(timer);
    },
  );

  // A pull request opened here or elsewhere shows at once, not at the next read.
  createEffect(
    () => [props.task, sessions.get(props.task)?.pull_requests.length ?? 0] as const,
    ([id, count], before) => {
      if (before !== undefined && before[0] === id && before[1] !== count) void ship.load(id);
    },
  );

  const list = () => ship.pulls() ?? [];
  const plan = createMemo(() =>
    planOf(list(), { skipReview: skipReview(), repoName: ship.repoName }),
  );
  const order = () => mergeOrder(list());
  const allowed = () => allowedMethods(order());
  const chosenMethod = () => {
    const wanted = method();
    return wanted !== undefined && allowed().includes(wanted) ? wanted : defaultMethod(allowed());
  };
  const reviewer = () =>
    typed().trim() !== "" ? typed().trim() : (picked() ?? reviewerChoices(list())[0]);
  const needReview = () => {
    const who = reviewer();
    return order()
      .filter(
        (one) => one.pull.review !== "approved" && who !== undefined && !askedOf(one).includes(who),
      )
      .map((one) => one.pull);
  };
  const worktrees = () => (ship.detail()?.repos ?? []).filter((repo) => repo.mode === "write");
  const archived = () => sessions.get(props.task)?.archived === true;
  const taskActions = useTaskActions();
  const drafts = () =>
    list()
      .filter((one) => one.pull.state === "draft")
      .map((one) => one.pull);

  return (
    <div class="flex flex-col gap-4 p-4">
      <Show
        when={ship.pulls() !== undefined}
        fallback={
          <Show when={ship.error()} fallback={<p class="m-0 text-muted">Loading…</p>}>
            {(text) => (
              <p role="alert" class="m-0 text-error">
                {text()}
              </p>
            )}
          </Show>
        }
      >
        <Steps plan={plan()} pulls={list()} />
        <Show when={list().length > 0}>
          <PullsView pulls={list()} ship={ship} />
        </Show>
        <section
          aria-label="Next"
          class="rounded-box border bg-card px-4 py-3"
          style={{ "border-color": TONE_COLOR[plan().tone] }}
        >
          <div class="mb-1 text-small font-medium" style={{ color: TONE_COLOR[plan().tone] }}>
            {plan().title}
          </div>
          <p class="m-0">{plan().text}</p>
          <Show when={list().length === 0}>
            <OpenPullRequests task={props.task} class="mt-3" />
          </Show>
          <div class="mt-3 flex flex-col gap-2 desk:flex-row desk:flex-wrap desk:items-center">
            <Show when={plan().action === "ready"}>
              <Button
                variant="primary"
                disabled={ship.busy()}
                onClick={() => void ship.markReady(drafts())}
              >
                {drafts().length === 1
                  ? "Mark 1 pull request ready"
                  : `Mark ${drafts().length} pull requests ready`}
              </Button>
            </Show>
            <Show when={plan().action === "review"}>
              <ReviewerPicker
                choices={reviewerChoices(list())}
                picked={reviewer()}
                typed={typed()}
                onPick={setPicked}
                onType={setTyped}
              />
              <Button
                variant="primary"
                disabled={ship.busy() || reviewer() === undefined || !isReviewer(reviewer() ?? "")}
                onClick={() => {
                  const who = reviewer();
                  if (who !== undefined) void ship.askReview(who, needReview());
                }}
              >
                {reviewer() === undefined
                  ? "Ask for a second review"
                  : `Ask ${reviewer()} to review`}
              </Button>
            </Show>
            <Show when={plan().at === "review"}>
              <Button disabled={ship.busy()} onClick={() => setSkipReview(true)}>
                Skip the second review
              </Button>
            </Show>
            <Show when={plan().action === "merge"}>
              <div class="flex flex-wrap gap-2" role="group" aria-label="Merge method">
                <For each={allowed()}>
                  {(one) => (
                    <Button selected={chosenMethod() === one} onClick={() => setMethod(one)}>
                      {METHOD_LABEL[one]}
                    </Button>
                  )}
                </For>
              </div>
              <Button
                variant="primary"
                disabled={ship.busy()}
                onClick={() => {
                  // Read again first: the dialog opens only if the task is still ready to merge.
                  void ship.load(props.task).then((fresh) => {
                    if (fresh === undefined) return;
                    const now = planOf(fresh, {
                      skipReview: skipReview(),
                      repoName: ship.repoName,
                    });
                    if (now.action !== "merge") return;
                    const pulls = mergeOrder(fresh);
                    const wanted = method();
                    const allowedNow = allowedMethods(pulls);
                    setBatch({
                      pulls,
                      method:
                        wanted !== undefined && allowedNow.includes(wanted)
                          ? wanted
                          : defaultMethod(allowedNow),
                    });
                  });
                }}
              >
                {order().length === 1
                  ? "Merge the pull request"
                  : `Merge the ${order().length} pull requests in order`}
              </Button>
            </Show>
            <Show when={plan().action === "cleanup"}>
              <Button
                disabled={ship.busy() || worktrees().length === 0}
                onClick={() => setDeleting(true)}
              >
                {worktrees().length === 1
                  ? "Delete the worktree"
                  : `Delete the ${worktrees().length} worktrees`}
              </Button>
              <Button
                disabled={archived()}
                onClick={() => {
                  const session = sessions.get(props.task);
                  if (session !== undefined) taskActions.archive(session);
                }}
              >
                {archived() ? "Task archived" : "Archive the task"}
              </Button>
            </Show>
          </div>
          <Show
            when={
              batch() === undefined && !deleting()
                ? (ship.problem() ?? taskActions.problem())
                : undefined
            }
          >
            {(text) => (
              <p role="alert" class="mt-3 mb-0 text-small whitespace-pre-line text-error">
                {text()}
              </p>
            )}
          </Show>
        </section>
        <Show when={ship.error()}>
          {(text) => (
            <p role="alert" class="m-0 text-small text-error">
              {text()}
            </p>
          )}
        </Show>
      </Show>
      <MergeDialog
        open={batch() !== undefined}
        actions={ship}
        pulls={batch()?.pulls ?? []}
        method={batch()?.method ?? chosenMethod()}
        onClose={() => {
          setBatch(undefined);
          ship.clearProgress();
        }}
      />
      <DeleteDialog
        open={deleting()}
        ship={ship}
        repos={worktrees().map((repo) => repo.name)}
        onClose={() => setDeleting(false)}
      />
      <ArchiveDialog actions={taskActions} />
    </div>
  );
}
