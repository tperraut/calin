import { Select } from "../../ui/Select";
import { createEffect, createMemo, createSignal, For, Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { TaskChangesContext, unavailable, type Comparison } from "./useTaskChanges";

export function BranchPicker(props: { task: string; repo: Comparison }) {
  const { api } = useContext(AppDataContext);
  const changes = useContext(TaskChangesContext);
  const id = createMemo(() => props.repo.session_repo_id);
  const selected = () => props.repo.choice;
  const [branches, setBranches] = createSignal<string[]>([]);
  const [problem, setProblem] = createSignal<string>();
  const [refresh, setRefresh] = createSignal(0);
  createEffect(
    () => [props.task, id(), refresh()] as const,
    ([task, repo]) => {
      let current = true;
      api.listBranches(task, repo).then(
        (names) => {
          if (!current) return;
          setBranches(names);
          setProblem(undefined);
        },
        (error: unknown) => {
          if (current) setProblem(messageOf(error));
        },
      );
      return () => {
        current = false;
      };
    },
  );
  const options = () => {
    const branch = selected();
    return branch && !branches().includes(branch) ? [branch, ...branches()] : branches();
  };
  return (
    <div class="px-3 py-1 text-small text-muted">
      <label class="flex items-center gap-2">
        Compare with
        <Select
          label={`Compare ${props.repo.name} against`}
          onFocus={() => setRefresh((n) => n + 1)}
          class="flex-1 desk:min-h-7"
          onChange={(branch) => changes.choose(id(), branch)}
        >
          <option value="" selected={!selected()}>
            Automatic
          </option>
          <For each={options()}>
            {(branch) => (
              <option value={branch} selected={branch === selected()}>
                {branch}
              </option>
            )}
          </For>
        </Select>
      </label>
      <Show when={problem()}>
        {(text) => (
          <p role="alert" class="m-0 py-1 text-error wrap-anywhere">
            Could not list branches: {text()}
          </p>
        )}
      </Show>
    </div>
  );
}

export function ChangesAgainst(props: { repo: Comparison | undefined; class?: string }) {
  return (
    <>
      <Show when={props.repo && unavailable(props.repo)}>
        <span
          role="alert"
          class={`min-w-0 text-small text-error wrap-anywhere ${props.class ?? ""}`}
        >
          Cannot compare against {props.repo?.choice}. Choose another branch or Automatic.
        </span>
      </Show>
      <Show when={props.repo?.target}>
        {(target) => (
          <span class={`min-w-0 text-small text-muted wrap-anywhere ${props.class ?? ""}`}>
            Changes against <span class="font-code text-text">{target()}</span>
            {!props.repo?.choice && props.repo?.pull_request === undefined
              ? " (no pull request yet)"
              : ""}
          </span>
        )}
      </Show>
    </>
  );
}
