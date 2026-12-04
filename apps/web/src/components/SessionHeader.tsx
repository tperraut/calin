import {
  createEffect,
  createMemo,
  createSignal,
  createUniqueId,
  For,
  onSettled,
  Show,
  useContext,
} from "solid-js";
import type { Session } from "@calin/client/gen/Session";
import type { SessionRepo } from "@calin/client/gen/SessionRepo";
import { agentUsage, limitsOf, sessionTreeUsage } from "../lib/sessionUse";
import { runnerLabel } from "../lib/format";
import { createRequest, type Request } from "../lib/request";
import { agentMayWrite, canAttach, canInterrupt, canStop, permissionModeLook } from "../lib/status";
import { sessionPath } from "../panels/registry";
import { AppContext } from "../state/app";
import { onCommand, titleWithKey } from "../state/shortcuts";
import { repoStrip } from "../state/sessionRepos";
import type { SessionStore } from "../state/sessionStore";
import type { SessionTree } from "../state/sessionTree";
import { AttachRepo } from "./AttachRepo";
import { UsageMeter } from "./UsageMeter";
import { SessionStatusBadge } from "./Badge";
import { LinkChips, SessionOrigin } from "./SessionChips";
import { SessionLinks } from "./WorkLinking";
import { PullRequestSection } from "./PullRequestSection";
import { RepoStrip } from "./RepoStrip";
import { SetupNotices } from "./SetupNotices";
import { AfterMergeOffer } from "./AfterMergeOffer";
import type { WorktreeInfo } from "@calin/client/gen/WorktreeInfo";
import { afterMergeOffer } from "../lib/afterMerge";
import { afterMergeDismissed } from "../state/afterMerge";
import { currentShipPlan, ShipAction, shipOffered } from "./ShipAction";
import { ShipForm } from "./ShipForm";

/**
 * The repos whose worktree was deleted by the clean-up (workspace spec,
 * section 2), each with the way to put it back.
 */
function RemovedWorktrees(props: { store: SessionStore }) {
  const removed = () =>
    props.store.repos().filter((repo) => props.store.view().removedWorktrees.includes(repo.id));
  return (
    <For each={removed()} keyed={(repo) => repo.id}>
      {(repo) => {
        const restore = createRequest(() => props.store.restoreWorktree(repo().id));
        return (
          <div
            class="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted"
            data-part="worktree-removed"
          >
            <span>
              The worktree of <span class="font-medium text-fg">{repo().name}</span> was deleted;
              its branch and the committed changes stay.
            </span>
            <button
              type="button"
              class="btn min-h-11 lg:min-h-8"
              disabled={restore.busy()}
              onClick={() => void restore.run()}
            >
              {restore.busy() ? "Recreating…" : "Recreate worktree"}
            </button>
            <Show when={restore.error()}>
              {(message) => (
                <span role="alert" class="text-tone-danger">
                  {message()}
                </span>
              )}
            </Show>
          </div>
        );
      }}
    </For>
  );
}

const pendingLabel = (count: number): string =>
  count === 1 ? "1 request needs you" : `${count} requests need you`;

/**
 * Title, status, the two ways to halt a session, the strip of its repos (which
 * scopes the panels, and has the way to add one), and what follows review: the way to open its pull requests, then the
 * pull requests themselves. No button changes anything by itself: the status,
 * the repo set and the pull requests follow the session's events.
 */
export function SessionHeader(props: {
  store: SessionStore;
  /** Whether the ship form is asked for; it shows only while the session can be shipped. */
  shipOpen: boolean;
  onShipOpen: (open: boolean) => void;
  /** The session repo id the panels are scoped to; undefined for every repo. */
  scope: string | undefined;
  onScope: (repo: SessionRepo | undefined) => void;
  /** Puts a message for the agent in the message box: what failed on the pull requests. */
  onSendBack?: (text: string) => void;
}) {
  const app = useContext(AppContext);
  const [attaching, setAttaching] = createSignal(false);
  const stop = createRequest(() => props.store.stop());
  const interrupt = createRequest(() => props.store.interrupt());
  const archive = createRequest(() => props.store.setArchived(true));
  // Over, and not archived yet (workspace spec, section 5).
  const archivable = (): boolean => {
    const status = props.store.status();
    return (
      status !== null &&
      status !== undefined &&
      !agentMayWrite(status) &&
      props.store.session()?.archived !== true
    );
  };
  onSettled(() =>
    onCommand("stop-agent", () => {
      if (canStop(props.store.status())) void stop.run();
    }),
  );

  const title = (): string => props.store.session()?.title ?? "Session";
  const pendingCount = (): number =>
    props.store.synced() ? props.store.view().pendingPermissions.length : 0;
  const plan = createMemo(() => currentShipPlan(props.store));
  const shippable = createMemo(() => shipOffered(props.store, plan()));
  const hasPullRequests = (): boolean => props.store.delivery.pullRequests().length > 0;
  // The lines come from the list the Changes panel reads (`store.changes`), not a fetch of their own.
  const strip = createMemo(() =>
    repoStrip(
      props.store.repos(),
      props.store.changes.list(),
      props.store.delivery.pullRequests(),
      props.store.links(),
    ),
  );
  // A form left open must not come back by itself the next time the session is in review.
  createEffect(shippable, (offered) => {
    if (!offered) props.onShipOpen(false);
  });

  function toggleAttach(): void {
    // The list may be from another screen, or never read: ask for today's.
    if (!attaching()) app.loadRepos();
    setAttaching((open) => !open);
  }

  return (
    <>
      <header class="border-b border-line bg-surface px-2 py-1.5 lg:px-4">
        <div class="flex items-center gap-2">
          <a href="/" aria-label="Back to sessions" class="btn btn-ghost px-0 lg:hidden">
            <span aria-hidden="true">←</span>
          </a>
          <h1 class="min-w-0 flex-1 truncate font-semibold">{title()}</h1>
          {/* Shown only while they can act: a dead button costs a phone's title its room. */}
          <HaltButton
            request={archive}
            offered={archivable()}
            label="Archive"
            busyLabel="Archiving…"
            title="Take the session out of the list; it stays whole, and comes back with Unarchive"
            class="btn btn-ghost px-2.5"
          />
          <HaltButton
            request={interrupt}
            offered={canInterrupt(props.store.status())}
            label="Interrupt"
            busyLabel="Interrupting…"
            title="End the current turn; the session stays open for review"
            class="btn px-2.5"
          />
          <HaltButton
            request={stop}
            offered={canStop(props.store.status())}
            label="Stop"
            busyLabel="Stopping…"
            title={titleWithKey("End the agent and cancel the session", "stop-agent")}
            class="btn px-2.5 text-tone-danger hover:not-disabled:border-tone-danger"
          />
        </div>
        <div class="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-muted">
          <Show when={props.store.status()}>
            {(status) => <SessionStatusBadge status={status()} />}
          </Show>

          <Show when={props.store.session()}>
            {(session) => <SessionOrigin session={session()} class="-my-2.5" />}
          </Show>
          <LinkChips links={props.store.links()} class="-my-2.5" />
          <Show when={pendingCount() > 0}>
            <span class="font-medium text-tone-attention">{pendingLabel(pendingCount())}</span>
          </Show>
          <Show when={props.store.session()}>
            {(session) => <SessionDetails store={props.store} session={session()} />}
          </Show>
          <Show when={props.store.session()}>
            {(session) => (
              <SessionLinks
                sessionId={session().id}
                links={props.store.links()}
                defaultRepo={props.store.repos().find((repo) => repo.primary)?.repo_id}
              />
            )}
          </Show>
          <Show when={props.store.session()}>
            {(session) => <SessionUse store={props.store} session={session()} />}
          </Show>
          {/* A row of its own on a desk; on a phone its one control fits beside the status. */}
          <div class="max-w-full min-w-0 lg:basis-full">
            <RepoStrip
              entries={strip()}
              scope={props.scope}
              onScope={props.onScope}
              attaching={attaching()}
              attachable={canAttach(props.store.status())}
              onAttach={toggleAttach}
              now={props.store.delivery.now()}
            />
          </div>
        </div>
        <RemovedWorktrees store={props.store} />
        <SetupNotices store={props.store} />
        <SessionAfterMerge store={props.store} />
        <SessionFamily store={props.store} />
        {/* The one place that ships: the API opens or updates every repo's pull request at once. */}
        <Show when={shippable() || hasPullRequests()}>
          <div class="flex flex-wrap items-center gap-x-3 gap-y-1 pb-1 text-xs text-muted">
            <ShipAction
              store={props.store}
              open={props.shipOpen}
              onOpen={() => props.onShipOpen(!props.shipOpen)}
            />
            <Show when={hasPullRequests()}>
              <PullRequestSection store={props.store} onSendBack={props.onSendBack} />
            </Show>
          </div>
        </Show>
      </header>
      <Show when={props.shipOpen && shippable()}>
        <ShipForm store={props.store} plan={plan()} onClose={() => props.onShipOpen(false)} />
      </Show>
      <Show when={attaching()}>
        <AttachRepo
          registry={app.repos()}
          attached={props.store.repos()}
          enabled={canAttach(props.store.status())}
          onAttach={(request) => props.store.attachRepo(request)}
          onRetry={() => app.loadRepos()}
          onClose={() => setAttaching(false)}
        />
      </Show>
      <HaltFailure verb="interrupt" error={interrupt.error()} />
      <HaltFailure verb="stop" error={stop.error()} />
      <HaltFailure verb="archive" error={archive.error()} />
    </>
  );
}

/** The tree's estimated cost and the plan windows of its runners (integrations spec, section 1). */
function SessionUse(props: { store: SessionStore; session: Session }) {
  const app = useContext(AppContext);
  const used = createMemo(() =>
    sessionTreeUsage(props.store.view().usage, props.session.id, props.store.tree().sessions),
  );
  const parts = createMemo(() => [
    ...props.store.view().agents.map((agent) => ({
      label: `${agent.role} · ${agent.runner}`,
      used: agentUsage(agent),
    })),
    ...props.store.tree().children.map((child) => ({
      label: `Child: ${child.title}`,
      used: child.usage ?? { tokens: 0, cost_usd: 0 },
    })),
  ]);
  const runners = createMemo(() => [
    ...new Set([props.session.runner, ...props.store.view().agents.map((agent) => agent.runner)]),
  ]);
  return (
    <UsageMeter
      used={used()}
      limits={limitsOf(app.limits(), runners())}
      now={app.now()}
      parts={parts()}
    />
  );
}

/** Interrupt or Stop: shown while the session's status allows it, or while its request is on its way. */
function HaltButton(props: {
  request: Request;
  offered: boolean;
  label: string;
  busyLabel: string;
  title: string;
  class: string;
}) {
  return (
    <Show when={props.offered || props.request.busy()}>
      <button
        type="button"
        class={props.class}
        title={props.title}
        disabled={props.request.busy()}
        onClick={() => void props.request.run()}
      >
        {props.request.busy() ? props.busyLabel : props.label}
      </button>
    </Show>
  );
}

function HaltFailure(props: { verb: string; error: string | undefined }) {
  return (
    <Show when={props.error}>
      {(message) => (
        <p role="alert" class="border-b border-line bg-danger-soft px-3 py-2 text-sm">
          Could not {props.verb} the session: {message()}
        </p>
      )}
    </Show>
  );
}

/**
 * The runner, the cost and the permission mode. On a phone they fold behind
 * one line naming the mode and the runner; from `lg` they are always in view.
 */
function SessionDetails(props: { store: SessionStore; session: Session }) {
  const [open, setOpen] = createSignal(false);
  const detailsId = createUniqueId();
  const mode = () => permissionModeLook(props.session.permission_mode);
  return (
    <>
      <button
        type="button"
        class="-mx-1 inline-flex min-h-11 items-center gap-1 px-1 lg:hidden"
        aria-expanded={open() ? "true" : "false"}
        aria-controls={detailsId}
        onClick={() => setOpen((was) => !was)}
      >
        {mode().label} · <span class="font-mono">{runnerLabel(props.session)}</span>
        <span aria-hidden="true" class={["transition-transform", { "rotate-90": open() }]}>
          ▸
        </span>
      </button>
      <div
        id={detailsId}
        class={[
          "min-w-0 basis-full flex-wrap items-center gap-x-2 gap-y-1 pb-1 lg:flex lg:basis-auto lg:pb-0",
          open() ? "flex" : "hidden",
        ]}
      >
        <span data-part="runner" class="font-mono">
          {runnerLabel(props.session)}
        </span>
        <span title={mode().hint}>
          Permissions: <span class="font-medium text-fg">{mode().label}</span>
        </span>
      </div>
    </>
  );
}

/** The session's parent and children, each leading to its own session; nothing for a lone session. */
function SessionFamily(props: { store: SessionStore }) {
  const tree = createMemo(() => props.store.tree());
  const parentId = (): string | undefined => props.store.session()?.parent_session_id ?? undefined;
  return (
    <Show when={parentId() !== undefined || tree().children.length > 0}>
      <div
        data-part="family"
        class="flex flex-wrap items-center gap-x-2 gap-y-1 pt-0.5 text-xs text-muted"
      >
        <Show when={parentId()}>
          {(id) => (
            <a
              href={sessionPath(id())}
              class="inline-flex min-h-11 max-w-full min-w-0 items-center gap-1 lg:min-h-0"
            >
              <span class="shrink-0">Child of</span>
              <span class="truncate font-medium text-accent underline underline-offset-4">
                {tree().parent?.title ?? "its parent session"}
              </span>
            </a>
          )}
        </Show>
        <Show when={tree().children.length > 0}>
          <ChildChips tree={tree()} />
        </Show>
      </div>
    </Show>
  );
}

function ChildChips(props: { tree: SessionTree }) {
  return (
    <ul
      aria-label="Child sessions"
      // One row on a phone, scrolled sideways: several children must not push the panels down.
      class="flex max-w-full min-w-0 items-center gap-1 [scrollbar-width:none] overflow-x-auto lg:flex-wrap lg:overflow-visible"
    >
      <For each={props.tree.children} keyed={(child) => child.id}>
        {(child) => (
          <li class="max-w-[80%] min-w-0 shrink-0 lg:max-w-full lg:shrink">
            <a
              href={sessionPath(child().id)}
              class="flex min-h-11 max-w-full min-w-0 items-center gap-1.5 rounded border border-line px-1.5 hover:border-muted lg:min-h-0 lg:py-0.5"
            >
              <span class="truncate font-medium text-fg">{child().title}</span>
              <SessionStatusBadge status={child().status} />
            </a>
          </li>
        )}
      </For>
    </ul>
  );
}

/**
 * Once the session's pull requests are merged or closed: delete its worktrees, archive it
 * (GitHub work spec, section 3, "After a merge"). The worktrees are read only for a session
 * that has pull requests, and again when their states change.
 */
function SessionAfterMerge(props: { store: SessionStore }) {
  const app = useContext(AppContext);
  const [trees, setTrees] = createSignal<WorktreeInfo[]>([]);
  const read = (): void => {
    app.listWorktrees().then(setTrees, () => setTrees([]));
  };
  createEffect(
    () => {
      const session = props.store.session();
      if (!session) return "";
      const pulls = session.pull_requests.map((pull) => pull.state).join();
      return session.linked_pull_requests.length > 0 || pulls !== ""
        ? `${pulls}|${session.archived}`
        : "";
    },
    (key) => {
      if (key !== "") read();
    },
  );
  const offer = createMemo(() => {
    const session = props.store.session();
    return session ? afterMergeOffer(session, trees(), afterMergeDismissed()) : undefined;
  });
  return <Show when={offer()}>{(one) => <AfterMergeOffer offer={one()} onDone={read} />}</Show>;
}
