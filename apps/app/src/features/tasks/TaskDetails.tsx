import type { Session } from "@calin/client/gen/Session";
import { For, Show, useContext } from "solid-js";
import { href } from "../../app/address";
import { AppDataContext } from "../../app/data";
import {
  ATTENTION_TEXT,
  attentionOf,
  repoLines,
  taskStateOf,
  type PullLine,
} from "../../model/task";
import { Button } from "../../ui/Button";
import { CiTag } from "../../ui/CiTag";
import { IconButton } from "../../ui/IconButton";
import { StateIcon } from "../../ui/StateIcon";
import { useSessionDetail } from "../../app/sessionDetail";
import { OpenIn } from "../details/OpenIn";
import { StateChip } from "../github/Chips";
import { previewParam } from "../github/model";
import { workStoreOf } from "../github/work";

/** The editor buttons of a line: a desk can open the repo's worktree, a phone cannot. */
function Editors(props: { path: string | undefined }) {
  const target = () => (props.path === undefined ? undefined : { path: props.path });
  return (
    <>
      <OpenIn editor="zed" target={target()} />
      <OpenIn editor="vscode" target={target()} />
    </>
  );
}

/**
 * One pull request, or the lack of one: its number, state and CI tag, then Zed, VS Code and the
 * button that opens it (README: every line of a repo has them, as the prototype draws).
 */
function PullRow(props: { repoId: string; pull?: PullLine; desk: boolean; worktree?: string }) {
  const { api } = useContext(AppDataContext);
  const work = workStoreOf(api);
  const link = (number: number) =>
    href({
      view: "github",
      list: "pulls",
      preview: previewParam(work.repoKey({ repo_id: props.repoId }), number),
    });
  return (
    <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
      <Show
        when={props.pull}
        fallback={<span class="min-w-0 flex-1 text-muted">No pull request yet</span>}
      >
        {(pull) => (
          <span class="flex min-w-0 flex-1 flex-wrap items-center gap-2">
            <span class="text-muted">#{pull().number}</span>
            <Show when={pull().state} fallback={<span class="text-muted">linked</span>}>
              {(state) => <StateChip plain state={state()} />}
            </Show>
            <Show when={pull().checks}>{(checks) => <CiTag state={checks()} />}</Show>
          </span>
        )}
      </Show>
      <Show when={props.desk}>
        <Editors path={props.worktree} />
      </Show>
      <Show when={props.pull}>
        {(pull) => (
          <Show
            when={props.desk}
            fallback={
              <Button size="small" href={link(pull().number)}>
                Open
              </Button>
            }
          >
            <IconButton
              icon="openExternal"
              variant="boxed"
              size={14}
              label="Open the pull request"
              href={link(pull().number)}
            />
          </Show>
        )}
      </Show>
    </div>
  );
}

/**
 * What a task's card tells: why the task is in its state, then its repos and, under each, its
 * pull requests. On a desk each repo has its Zed and VS Code buttons; a phone cannot open an
 * editor, so it only opens the pull request. `onOpen` runs when a link in it is followed.
 */
export function TaskDetails(props: { session: Session; desk: boolean; onOpen: () => void }) {
  const { api } = useContext(AppDataContext);
  const work = workStoreOf(api);
  const repos = () => repoLines(props.session, (repoId) => work.repoName({ repo_id: repoId }));
  const detail = useSessionDetail(() => props.session.id);
  const worktreeOf = (repoId: string) =>
    detail.detail()?.repos.find((repo) => repo.repo_id === repoId)?.path;
  return (
    <div
      class="flex flex-col gap-3 text-small desk:gap-2"
      onClick={(event) => {
        if ((event.target as Element).closest("a") !== null) props.onOpen();
      }}
    >
      <div class="flex items-start gap-2">
        <span class="flex h-5 flex-none items-center desk:h-4">
          <StateIcon state={taskStateOf(props.session)} size={14} />
        </span>
        <span class="min-w-0 flex-1">{ATTENTION_TEXT[attentionOf(props.session)]}</span>
      </div>
      <For each={repos()}>
        {(repo) => (
          <div class="flex flex-col gap-1">
            <span class="font-code text-mono text-text">{repo.name}</span>
            <For
              each={repo.pulls}
              fallback={
                <PullRow
                  repoId={repo.repoId}
                  desk={props.desk}
                  worktree={worktreeOf(repo.repoId)}
                />
              }
            >
              {(pull) => <PullRow repoId={repo.repoId} pull={pull} desk={props.desk} />}
            </For>
          </div>
        )}
      </For>
      <Show when={repos().length === 0}>
        <span class="text-muted">No repo attached yet.</span>
      </Show>
    </div>
  );
}
