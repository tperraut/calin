import { createEffect, createMemo, createSignal, For, Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { canShip } from "../../model/task";
import { Button } from "../../ui/Button";
import { Failure } from "../../ui/Failure";
import { Icon } from "../../ui/Icon";
import { useSessionView } from "../flow/useSessionView";
import { RepoName, StateChip } from "../github/Chips";
import { safeUrl } from "../github/model";
import { shipFailures, shipOutcome, type ShipLine } from "./openPulls";
import { useTaskChanges } from "./useTaskChanges";

/**
 * Opens the task's pull requests by hand: each repo it writes to that has changes is committed,
 * pushed and gets a draft pull request (`POST /sessions/{id}/ship`, never a merge). Then one
 * line per repo: its pull request, why it failed, or that it is on its way. Shown only while the
 * server takes a ship (review or shipping). The Changes tool and the Ship tool both show it.
 */
export function OpenPullRequests(props: { task: string; class?: string }) {
  const { api, sessions } = useContext(AppDataContext);
  const session = () => sessions.get(props.task);
  const events = useSessionView(() => props.task);
  const changes = useTaskChanges(() => props.task);
  // The transcript's length when the user clicked: what came after is this ship's.
  const [mark, setMark] = createSignal<number | undefined>();
  const [busy, setBusy] = createSignal(false);
  const [problem, setProblem] = createSignal<string | undefined>();
  createEffect(
    () => props.task,
    () => {
      setMark(undefined);
      setProblem(undefined);
      setBusy(false);
    },
  );

  const shippable = () => {
    const status = session()?.status;
    return status !== undefined && canShip(status);
  };
  const repos = () =>
    (session()?.attached_repos ?? [])
      .filter((repo) => repo.mode === "write")
      .map((repo) => ({
        id: repo.id,
        name: repo.name,
        changed: (changes.list() ?? []).some(
          (one) => one.session_repo_id === repo.id && one.files.length > 0,
        ),
      }));
  const pulls = () => events.view().pullRequests;
  const outcome = createMemo(() => {
    const from = mark();
    const failures = from === undefined ? [] : shipFailures(events.view().transcript, from);
    return shipOutcome(repos(), pulls(), failures, from !== undefined);
  });
  const label = () => {
    if (busy()) return "Opening…";
    return pulls().length === 0 ? "Open draft pull requests" : "Update the pull requests";
  };

  const open = () => {
    if (busy()) return;
    setBusy(true);
    setProblem(undefined);
    setMark(events.view().transcript.length);
    const task = props.task;
    api.shipSession(task, { draft: true }).then(
      () => setBusy(false),
      (error: unknown) => {
        setBusy(false);
        // The user moved to another task meanwhile: the failure is not that one's.
        if (task !== props.task) return;
        setMark(undefined);
        setProblem(`Not opened: ${messageOf(error)}`);
      },
    );
  };

  const Line = (line: ShipLine) => (
    <li class="flex flex-wrap items-center gap-2">
      <RepoName name={line.repo} />
      {line.kind === "pending" ? (
        <span class="text-muted">Opening…</span>
      ) : line.kind === "failed" ? (
        <span class="min-w-0 break-words text-error">{line.text}</span>
      ) : (
        <>
          <Show when={safeUrl(line.pull.url)} fallback={<span>#{line.pull.number}</span>}>
            {(url) => (
              <a href={url()} target="_blank" rel="noopener noreferrer">
                #{line.pull.number}
              </a>
            )}
          </Show>
          <StateChip state={line.pull.state} plain />
        </>
      )}
    </li>
  );

  return (
    <Show when={shippable() || mark() !== undefined}>
      <section aria-label="Pull requests of the task" class={["flex flex-col gap-2", props.class]}>
        <div class="flex flex-wrap items-center gap-2">
          <Button disabled={busy() || !shippable()} onClick={open}>
            <Icon name="pullRequest" size={16} />
            {label()}
          </Button>
          <span class="text-small text-muted">One draft per changed repo. Nothing is merged.</span>
        </div>
        <Show when={outcome().lines.length > 0 || outcome().others.length > 0}>
          <ul class="m-0 flex list-none flex-col gap-1 p-0 text-small" aria-live="polite">
            <For each={outcome().lines}>{(line) => Line(line)}</For>
            <For each={outcome().others}>
              {(text) => <li class="break-words text-error">{text}</li>}
            </For>
          </ul>
        </Show>
        <Failure message={problem()} />
      </section>
    </Show>
  );
}
