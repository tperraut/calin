// Settings, Projects: editing a repo's setup, checks and clean, and the commands agents proposed
// for it (workspace spec, section 6, "Repo commands"). Both write `.calin/repos.yaml`; the
// Commit bar of the page then commits it.
import type { Repo } from "@calin/client/gen/Repo";
import type { RepoCommandsSaved } from "@calin/client/gen/RepoCommandsSaved";
import type { RepoProposal } from "@calin/client/gen/RepoProposal";
import { createSignal, For, Show, untrack, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { Button } from "../../ui/Button";
import { Failure } from "../../ui/Failure";
import { Field } from "../../ui/Form";
import { TextArea, TextInput } from "./controls";
import { commandsOf, commandsText, currentOf, draftOf } from "./repoCommands";
import { SaveButton, SaveForm } from "./saveKey";
import { whileShown } from "./whileShown";

const KEY_LABEL = { setup: "Set-up", checks: "Checks", clean: "Clean" } as const;

/** The three commands of a declared repo, edited in place and saved to `repos.yaml`. */
export function RepoCommandsEditor(props: {
  repo: Repo;
  onSaved: (saved: RepoCommandsSaved) => void;
  onClose: () => void;
}) {
  const { api } = useContext(AppDataContext);
  // Read once: the editor edits the values the repo had when it opened.
  const [draft, setDraft] = createSignal(untrack(() => draftOf(props.repo)));
  const [busy, setBusy] = createSignal(false);
  const [problem, setProblem] = createSignal<string | undefined>();
  const closeIfShown = whileShown(() => props.onClose());
  const edit = (patch: Partial<ReturnType<typeof draft>>) =>
    setDraft((now) => ({ ...now, ...patch }));
  const save = async (): Promise<void> => {
    setBusy(true);
    setProblem(undefined);
    try {
      props.onSaved(await api.setRepoCommands(props.repo.id, commandsOf(draft())));
      closeIfShown();
    } catch (error) {
      setProblem(messageOf(error));
    } finally {
      setBusy(false);
    }
  };
  return (
    <SaveForm class="flex flex-col gap-3 border-t border-line px-4 py-3">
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
      <div class="flex flex-wrap items-center gap-2">
        <SaveButton disabled={busy()} onSave={() => void save()}>
          {busy() ? "Saving…" : "Save commands"}
        </SaveButton>
        <Button onClick={() => props.onClose()}>Cancel</Button>
        <span class="text-small text-muted">
          Written to <span class="font-code text-mono">.calin/repos.yaml</span>. Nothing is
          committed.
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
  onAccepted: (saved: RepoCommandsSaved, id: string) => void;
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
