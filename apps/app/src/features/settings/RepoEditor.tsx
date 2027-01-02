// Settings, Projects: editing a repo's branches and commands, and the commands agents proposed for
// it (workspace spec, section 6, "A repo's branches" and "Repo commands"). Both write
// `.calin/repos.yaml`; the Commit bar of the page then commits it.
import type { HomeStatus } from "@calin/client/gen/HomeStatus";
import type { Repo } from "@calin/client/gen/Repo";
import type { RepoSettingsSaved } from "@calin/client/gen/RepoSettingsSaved";
import type { RepoProposal } from "@calin/client/gen/RepoProposal";
import { createSignal, For, onSettled, Show, untrack, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { Button } from "../../ui/Button";
import { Failure } from "../../ui/Failure";
import { Field } from "../../ui/Form";
import { TextArea, TextInput } from "./controls";
import {
  commandsText,
  currentOf,
  draftOf,
  editedSince,
  settingsOf,
  type RepoDraft,
} from "./repoSettings";
import { SaveButton, SaveForm } from "./saveKey";
import { whileShown } from "./whileShown";

const HEADING = "m-0 pb-2 text-body font-semibold";
const KEY_LABEL = { setup: "Set-up", checks: "Checks", clean: "Clean" } as const;

/** One branch of a repo, chosen from those its clone has of `origin`; fixed until they are read. */
function BranchSelect(props: {
  label: string;
  value: string;
  branches: readonly string[] | undefined;
  /** What "" says, and whether it can be chosen. */
  none: string;
  optional: boolean;
  disabled: boolean;
  onChange: (branch: string) => void;
}) {
  const before = untrack(() => props.value);
  const choices = () =>
    [...new Set([...(props.branches ?? []), before, props.value])].filter((one) => one !== "");
  const missing = (branch: string) =>
    props.branches !== undefined && !props.branches.includes(branch);
  return (
    <select
      aria-label={props.label}
      disabled={props.disabled || props.branches === undefined || choices().length === 0}
      class="min-h-11 w-full min-w-0 cursor-pointer truncate rounded-box border border-line bg-panel px-3 text-body text-text disabled:cursor-default disabled:text-disabled desk:min-h-8"
      onChange={(event) => props.onChange(event.currentTarget.value)}
    >
      <option value="" disabled={!props.optional} selected={props.value === ""}>
        {props.none}
      </option>
      <For each={choices()}>
        {(branch) => (
          <option value={branch} selected={branch === props.value}>
            {missing(branch) ? `${branch} (not on origin)` : branch}
          </option>
        )}
      </For>
    </select>
  );
}

/**
 * A repo's branches and commands, edited in place with one Save. For a declared repo they go to
 * `repos.yaml`; a repo that is not declared has its default branch only, kept in Calin's clone.
 */
export function RepoEditor(props: {
  repo: Repo;
  /** `status` comes with a save that wrote `repos.yaml`. */
  onSaved: (repos: Repo[], status?: HomeStatus) => void;
  onClose: () => void;
}) {
  const { api } = useContext(AppDataContext);
  const [edits, setEdits] = createSignal<Partial<RepoDraft>>({});
  const draft = (): RepoDraft => ({ ...draftOf(props.repo), ...edits() });
  const [branches, setBranches] = createSignal<readonly string[]>();
  const [busy, setBusy] = createSignal<"save" | "refresh">();
  const [problem, setProblem] = createSignal<string>();
  const closeIfShown = whileShown(() => props.onClose());
  const edit = (patch: Partial<RepoDraft>) => setEdits((now) => ({ ...now, ...patch }));
  const readBranches = () =>
    api.listRepoBranches(props.repo.id).then(setBranches, (error: unknown) => {
      setBranches([]);
      setProblem(messageOf(error));
    });
  onSettled(() => {
    if (props.repo.available) void readBranches();
  });
  const run = async (what: "save" | "refresh", work: () => Promise<void>): Promise<void> => {
    setBusy(what);
    setProblem(undefined);
    try {
      await work();
    } catch (error) {
      setProblem(messageOf(error));
    } finally {
      setBusy(undefined);
    }
  };
  const save = () =>
    run("save", async () => {
      const sent = edits();
      if (props.repo.declared) {
        const saved = await api.setRepoSettings(props.repo.id, settingsOf(sent));
        props.onSaved(saved.repos, saved.status);
      } else {
        props.onSaved(await api.setDefaultBranch(props.repo.id, draft().default_branch));
      }
      // What was typed while it saved is still to be saved, and only that.
      if (edits() === sent) closeIfShown();
      else setEdits((now) => editedSince(sent, now));
    });
  const refresh = () =>
    run("refresh", async () => {
      props.onSaved(await api.refreshDefaultBranch(props.repo.id));
      // A declared repo's editor may hold other edits: it stays open.
      if (props.repo.declared) await readBranches();
      else closeIfShown();
    });
  const canSave = () =>
    busy() === undefined &&
    (props.repo.declared || branches()?.includes(draft().default_branch) === true);
  const branch = (key: "default_branch" | "dev_branch" | "prod_branch", label: string) => (
    <BranchSelect
      label={`${label} of ${props.repo.name}`}
      value={draft()[key]}
      branches={branches()}
      none={props.repo.declared ? "Not set" : "Choose a branch"}
      optional={props.repo.declared}
      disabled={busy() !== undefined}
      onChange={(value) => edit({ [key]: value })}
    />
  );
  return (
    <SaveForm class="flex flex-col gap-3 border-t border-line px-4 py-3">
      <section aria-label={`Branches of ${props.repo.name}`}>
        <h3 class={HEADING}>Branches</h3>
        <Field label="Default" hint="New tasks start from it, and pull requests target it.">
          {branch("default_branch", "Default branch")}
          <Show when={props.repo.available && props.repo.declared_default_branch === null}>
            <div>
              <Button disabled={busy() !== undefined} onClick={() => void refresh()}>
                {busy() === "refresh" ? "Asking GitHub…" : "Refresh from GitHub"}
              </Button>
            </div>
          </Show>
        </Field>
        <Show when={props.repo.declared}>
          <Field label="Test environment" hint="Agents are told its name.">
            {branch("dev_branch", "Test environment")}
          </Field>
          <Field
            label="Production"
            hint="Agents are told to target it or merge into it only when you ask."
          >
            {branch("prod_branch", "Production")}
          </Field>
        </Show>
        <Show when={props.repo.declared && !props.repo.available}>
          <p class="m-0 text-small text-muted">Clone this repo to choose its branches.</p>
        </Show>
      </section>
      <Show when={props.repo.declared}>
        <section aria-label={`Commands of ${props.repo.name}`}>
          <h3 class={HEADING}>Commands</h3>
          <Field label="Set-up" hint="Run in each new worktree before the agent starts.">
            <TextInput
              label={`Set-up of ${props.repo.name}`}
              value={draft().setup}
              mono
              onInput={(setup) => edit({ setup })}
            />
          </Field>
          <Field label="Checks" hint="One command per line, run in order to validate a change.">
            <TextArea
              label={`Checks of ${props.repo.name}`}
              value={draft().checks}
              rows={3}
              onInput={(checks) => edit({ checks })}
            />
          </Field>
          <Field
            label="Clean"
            hint="Run in a worktree when its task is archived, before Calin frees its build folders. Delete only what a build or an install makes again: never a tracked file, nothing that drops a database."
          >
            <TextInput
              label={`Clean of ${props.repo.name}`}
              value={draft().clean}
              placeholder="rm -rf node_modules .next"
              mono
              onInput={(clean) => edit({ clean })}
            />
          </Field>
        </section>
      </Show>
      <div class="flex flex-wrap items-center gap-2">
        <SaveButton disabled={!canSave()} onSave={() => void save()}>
          {busy() === "save" ? "Saving…" : "Save repo"}
        </SaveButton>
        <Button onClick={() => props.onClose()}>Cancel</Button>
        <span class="text-small text-muted">
          <Show
            when={props.repo.declared}
            fallback="This changes Calin's clone, not GitHub. Add the repo to .calin/repos.yaml to set its environments and commands."
          >
            Written to <span class="font-code text-mono">.calin/repos.yaml</span>. Nothing is
            committed.
          </Show>
        </span>
      </div>
      <Failure message={problem()} />
    </SaveForm>
  );
}

/** The commands agents proposed for one repo, each against the value it has today. */
export function RepoProposals(props: {
  repo: Repo;
  proposals: readonly RepoProposal[];
  onAccepted: (saved: RepoSettingsSaved, id: string) => void;
  onRejected: (id: string) => void;
}) {
  const { api } = useContext(AppDataContext);
  const [busy, setBusy] = createSignal(false);
  const [problem, setProblem] = createSignal<string | undefined>();
  const decide = async (work: () => Promise<void>): Promise<void> => {
    setBusy(true);
    setProblem(undefined);
    try {
      await work();
    } catch (error) {
      setProblem(messageOf(error));
    } finally {
      setBusy(false);
    }
  };
  const mono = "font-code text-mono whitespace-pre-wrap break-all";
  return (
    <Show when={props.proposals.length > 0}>
      <ul
        aria-label={`Proposals for ${props.repo.name}`}
        class="m-0 flex list-none flex-col gap-2 border-t border-line px-4 py-3"
      >
        <For each={props.proposals}>
          {(proposal) => (
            <li class="flex flex-col gap-1 rounded-box bg-window px-3 py-2">
              <span>
                An agent proposes a new <b>{KEY_LABEL[proposal.key]}</b>: {proposal.reason}
              </span>
              <span class="text-small text-muted">
                Today: <span class={mono}>{commandsText(currentOf(props.repo, proposal.key))}</span>
              </span>
              <span class="text-small">
                Proposed: <span class={mono}>{commandsText(proposal.value)}</span>
              </span>
              <div class="flex flex-wrap items-center gap-2">
                <Button
                  variant="primary"
                  disabled={busy()}
                  onClick={() =>
                    void decide(async () =>
                      props.onAccepted(await api.acceptRepoProposal(proposal.id), proposal.id),
                    )
                  }
                >
                  Accept
                </Button>
                <Button
                  disabled={busy()}
                  onClick={() =>
                    void decide(async () => {
                      await api.rejectRepoProposal(proposal.id);
                      props.onRejected(proposal.id);
                    })
                  }
                >
                  Reject
                </Button>
              </div>
            </li>
          )}
        </For>
      </ul>
      <Failure message={problem()} />
    </Show>
  );
}
