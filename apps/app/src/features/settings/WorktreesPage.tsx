// Settings, Worktrees: how long Calin should keep worktrees and archived tasks, every worktree on
// disk, and Clean up. The server stores the numbers but reclaims nothing on its own (docs/guide.md,
// "Cleaning up worktrees").
import type { CleanupPlan } from "@calin/client/gen/CleanupPlan";
import type { WorktreeInfo } from "@calin/client/gen/WorktreeInfo";
import { createSignal, For, onSettled, Show, useContext } from "solid-js";
import { taskHref } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { Button } from "../../ui/Button";
import { CleanupDialog } from "../cleanup/CleanupDialog";
import { requestFor } from "../cleanup/model";
import { agoOf } from "../github/model";
import { Card, Field, Page } from "../../ui/Form";
import { PathLink } from "../details/PathLink";
import { Note, NumberInput, SaveBar, WhenLoaded } from "./controls";
import { retentionOf, sizeOf, worktreeState, type WorktreeState } from "./model";
import { useSettingsStore } from "./store";

const STATE_WORDS: Readonly<Record<WorktreeState, { label: string; color: string }>> = {
  "in-use": { label: "in use", color: "var(--c-state-working)" },
  unsaved: { label: "work not shipped", color: "var(--c-state-question)" },
  safe: { label: "safe to delete", color: "var(--c-state-done)" },
};

function WorktreeRow(props: { worktree: WorktreeInfo }) {
  const state = () => STATE_WORDS[worktreeState(props.worktree)];
  return (
    <div class="flex flex-col gap-1 border-t border-line px-4 py-3 first:border-t-0">
      <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
        <span class="font-code text-mono">{props.worktree.repo_name}</span>
        <span class="min-w-0 flex-1 truncate font-code text-mono text-muted">
          {props.worktree.branch}
        </span>
        <span class="text-small" style={{ color: state().color }}>
          {state().label}
        </span>
      </div>
      <div class="font-code text-small break-all text-muted">
        <PathLink target={{ path: props.worktree.path }} />
      </div>
      <div class="flex flex-wrap gap-x-3 text-small text-muted">
        <a href={taskHref(props.worktree.session_id)} class="min-w-0 wrap-anywhere">
          {props.worktree.session_title}
        </a>
        <span>{agoOf(props.worktree.last_activity)}</span>
        <span>{sizeOf(props.worktree.size_bytes)}</span>
        <Show when={props.worktree.uncommitted > 0}>
          <span>{props.worktree.uncommitted} uncommitted</span>
        </Show>
        <Show when={props.worktree.unpushed > 0}>
          <span>{props.worktree.unpushed} unpushed</span>
        </Show>
      </div>
    </div>
  );
}

/** Every worktree still on disk, across all repos, and the clean-up of what no active task uses. */
function OnDisk() {
  const { api } = useContext(AppDataContext);
  const [list, setList] = createSignal<readonly WorktreeInfo[] | undefined>();
  const [problem, setProblem] = createSignal<string | undefined>();
  const [plan, setPlan] = createSignal<CleanupPlan | undefined>();
  const [planning, setPlanning] = createSignal(false);
  const load = () => {
    api.listWorktrees().then(
      (found) => {
        setList(found);
        setProblem(undefined);
      },
      (error: unknown) => setProblem(messageOf(error)),
    );
  };
  onSettled(load);
  const openCleanup = () => {
    setPlanning(true);
    api
      .cleanupPlan()
      .then(setPlan, (error: unknown) =>
        setProblem(`The clean-up could not be planned: ${messageOf(error)}`),
      )
      .finally(() => setPlanning(false));
  };
  return (
    <Card title="Worktrees on disk" count={list()?.length}>
      <div class="flex flex-wrap items-center gap-3 px-4 py-3">
        <Button disabled={planning()} onClick={openCleanup}>
          Clean up
        </Button>
        <span class="min-w-0 flex-1 text-small text-muted">
          The worktrees of archived tasks, and the branches Calin made for them once merged. You see
          the list before anything is deleted.
        </span>
      </div>
      <Show when={plan()} keyed>
        {(shown) => (
          <CleanupDialog
            mode="settings"
            plan={shown}
            run={async (items, discard) => {
              const done = await api.cleanUp(requestFor({ scope: "unused" }, items, discard));
              load();
              return done;
            }}
            onClose={() => setPlan(undefined)}
          />
        )}
      </Show>
      <Show when={problem()}>
        {(why) => (
          <p role="alert" class="m-0 px-4 py-3 text-error">
            The worktrees could not be listed: {why()}
          </p>
        )}
      </Show>
      <Show when={list()?.length === 0}>
        <Note>No worktree on disk.</Note>
      </Show>
      <For each={list()}>{(worktree) => <WorktreeRow worktree={worktree} />}</For>
      <Show when={(list()?.length ?? 0) > 0}>
        <Note>
          Calin deletes a branch only when you confirm it, only one it made for a task, and only
          once it is merged.
        </Note>
      </Show>
    </Card>
  );
}

/** `/settings/worktrees`. */
export function WorktreesPage() {
  const store = useSettingsStore();
  return (
    <Page title="Worktrees">
      <WhenLoaded store={store}>
        {(settings) => {
          const retention = () => retentionOf(settings().worktree_retention);
          const set = (patch: Partial<ReturnType<typeof retention>>) =>
            store.edit({ worktree_retention: { ...retention(), ...patch } });
          return (
            <>
              <Card title="Retention">
                <Note>
                  Calin stores these numbers but does not reclaim any worktree or delete any task
                  yet: nothing acts on them, and they never delete a branch.
                </Note>
                <Field label="Keep the last finished worktrees" hint="0 means no limit.">
                  <NumberInput
                    label="Number of finished worktrees to keep"
                    value={retention().keep_finished}
                    unit={retention().keep_finished === 0 ? "worktrees (no limit)" : "worktrees"}
                    onChange={(keep_finished) => set({ keep_finished })}
                  />
                </Field>
                <Field label="Reclaim idle worktrees after" hint="0 means no limit.">
                  <NumberInput
                    label="Days before an idle worktree is reclaimed"
                    value={retention().idle_days}
                    unit={retention().idle_days === 0 ? "days (no limit)" : "days"}
                    onChange={(idle_days) => set({ idle_days })}
                  />
                </Field>
                <Field label="Delete archived tasks after" hint="0 means no limit.">
                  <NumberInput
                    label="Days before an archived task is deleted"
                    value={retention().archived_days}
                    unit={retention().archived_days === 0 ? "days (no limit)" : "days"}
                    onChange={(archived_days) => set({ archived_days })}
                  />
                </Field>
              </Card>
              <SaveBar store={store} />
              <OnDisk />
            </>
          );
        }}
      </WhenLoaded>
    </Page>
  );
}
