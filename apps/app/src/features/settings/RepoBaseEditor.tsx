// Settings, Projects: choosing a repo's default branch, or taking the one GitHub has (workspace
// spec, section 6, "A repo's default branch").
import type { Repo } from "@calin/client/gen/Repo";
import { createSignal, For, onSettled, untrack, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { Button } from "../../ui/Button";
import { Failure } from "../../ui/Failure";
import { Field } from "../../ui/Form";
import { SaveButton, SaveForm } from "./saveKey";
import { whileShown } from "./whileShown";

/** The default branch of a repo with a clone, picked from the ones its clone has fetched. */
export function RepoBaseEditor(props: {
  repo: Repo;
  onSaved: (repos: Repo[]) => void;
  onClose: () => void;
}) {
  const { api } = useContext(AppDataContext);
  const [branches, setBranches] = createSignal<readonly string[]>();
  // Read once: the editor edits the value the repo had when it opened.
  const [choice, setChoice] = createSignal(untrack(() => props.repo.default_branch ?? ""));
  const [busy, setBusy] = createSignal<"save" | "refresh">();
  const [problem, setProblem] = createSignal<string>();
  onSettled(() => {
    api.listRepoBranches(props.repo.id).then(setBranches, (error: unknown) => {
      setBranches([]);
      setProblem(messageOf(error));
    });
  });
  const closeIfShown = whileShown(() => props.onClose());
  const known = () => branches()?.includes(choice()) === true;
  const placeholder = () => {
    if (branches() === undefined) return "Reading the branches…";
    return branches()?.length === 0 ? "No branch to choose" : "Choose a branch";
  };
  const run = async (what: "save" | "refresh", work: () => Promise<Repo[]>): Promise<void> => {
    setBusy(what);
    setProblem(undefined);
    try {
      props.onSaved(await work());
      closeIfShown();
    } catch (error) {
      setProblem(messageOf(error));
    } finally {
      setBusy(undefined);
    }
  };
  return (
    <SaveForm class="flex flex-col gap-3 border-t border-line px-4 py-3">
      <Field
        label="Base"
        hint="New tasks start from this branch, and pull requests and comparisons target it."
      >
        <select
          aria-label={`Base of ${props.repo.name}`}
          disabled={busy() !== undefined || !branches()?.length}
          class="min-h-11 w-full min-w-0 cursor-pointer truncate rounded-box border border-line bg-panel px-3 text-body text-text disabled:cursor-default disabled:text-disabled desk:min-h-8"
          onChange={(event) => setChoice(event.currentTarget.value)}
        >
          <option value="" disabled hidden={known()} selected={!known()}>
            {placeholder()}
          </option>
          <For each={branches()}>
            {(branch) => (
              <option value={branch} selected={branch === choice()}>
                {branch}
              </option>
            )}
          </For>
        </select>
      </Field>
      <div class="flex flex-wrap items-center gap-2">
        <SaveButton
          disabled={busy() !== undefined || !known()}
          onSave={() => void run("save", () => api.setDefaultBranch(props.repo.id, choice()))}
        >
          {busy() === "save" ? "Saving…" : "Save base"}
        </SaveButton>
        <Button
          disabled={busy() !== undefined}
          onClick={() => void run("refresh", () => api.refreshDefaultBranch(props.repo.id))}
        >
          {busy() === "refresh" ? "Asking GitHub…" : "Refresh from GitHub"}
        </Button>
        <Button onClick={() => props.onClose()}>Cancel</Button>
      </div>
      <p class="m-0 text-small text-muted">
        This changes Calin's clone, not GitHub. A refresh takes GitHub's default branch and replaces
        a branch chosen here.
      </p>
      <Failure message={problem()} />
    </SaveForm>
  );
}
