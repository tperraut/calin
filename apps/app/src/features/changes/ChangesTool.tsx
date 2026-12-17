import { useNavigate } from "@solidjs/router";
import { createEffect, createMemo, createSignal, For, onSettled, Show, useContext } from "solid-js";
import { href } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { FormFactorContext } from "../../app/formFactor";
import { useAddress } from "../../app/useAddress";
import { Button } from "../../ui/Button";
import { changedFiles, fileParam, readFileParam, type FileTarget } from "./changes";
import { ChangesAgainst } from "./ChangesAgainst";
import { ChangesPanel } from "./ChangesPanel";
import { DiffLines } from "./DiffLines";
import type { FileDiffView } from "./fileDiff";
import { LineCounts } from "./LineCounts";
import { anchorOf, type DiffLine, type LineAnchor } from "./lineDiff";
import { createReview, reviewMessage, reviewTargets, sameLine, type ReviewTarget } from "./review";
import { useSessionDetail } from "../../app/sessionDetail";
import { PathLink } from "../details/PathLink";
import { TaskChangesContext, unavailable } from "./useTaskChanges";

const commentsLabel = (count: number): string =>
  count === 1 ? "Send 1 comment" : `Send ${count} comments`;

/**
 * The Changes tool: one file's diff at full width (the right panel lists the files), where a
 * line takes a comment. The comments of the whole task wait in this browser until they are
 * sent, all at once, to one agent of the task.
 */
export function ChangesTool(props: { task: string }) {
  const { api, sessions, ui } = useContext(AppDataContext);
  const { desk } = useContext(FormFactorContext);
  const address = useAddress();
  const navigate = useNavigate();
  const changes = useContext(TaskChangesContext);
  const detail = useSessionDetail(() => props.task);
  const review = createMemo(() => createReview(props.task));

  const repos = () =>
    (changes.list() ?? []).map((repo) => ({ id: repo.session_repo_id, name: repo.name }));
  const fileParamHere = () => {
    const here = address();
    return here.view === "task" ? here.file : undefined;
  };
  const target = createMemo(() => readFileParam(fileParamHere(), repos()), {
    equals: (a: FileTarget | undefined, b: FileTarget | undefined) =>
      a?.sessionRepoId === b?.sessionRepoId && a?.path === b?.path,
  });
  // The file in the editors: its path is relative to its repo's worktree.
  const editorTarget = (file: FileTarget) => ({
    path: file.path,
    root: detail.detail()?.repos.find((repo) => repo.id === file.sessionRepoId)?.path,
  });
  const repoOfTarget = () =>
    changes.list()?.find((repo) => repo.session_repo_id === target()?.sessionRepoId);
  const changed = () => repoOfTarget()?.files.find((file) => file.path === target()?.path);

  // Opening the tool on a desk shows the right panel on its Changes tab, the list of files.
  onSettled(() => {
    if (!desk()) return;
    if (ui.isHidden("right")) ui.togglePanel("right");
    const here = address();
    if (here.view === "task" && here.panel !== "changes")
      navigate(href({ ...here, panel: "changes" }), { replace: true });
  });
  createEffect(
    () => {
      const here = address();
      const list = changes.list();
      if (
        here.view !== "task" ||
        here.tool !== "changes" ||
        !list ||
        changed() ||
        list.some((repo) => repo.pending)
      )
        return;
      const first = desk() ? changedFiles(list)[0]?.target : undefined;
      if (!here.file && !first) return;
      return href({
        ...here,
        panel: desk() ? "changes" : here.panel,
        file: first && fileParam(first),
      });
    },
    (next) => {
      if (next) navigate(next, { replace: true });
    },
  );

  const [view, setView] = createSignal<FileDiffView | undefined>();
  const [problem, setProblem] = createSignal<string | undefined>();
  const [editing, setEditing] = createSignal<LineAnchor | undefined>();
  const comparisonFile = createMemo(
    () => {
      const file = target();
      const repo = repoOfTarget();
      if (!file || !repo || !changed()) return;
      return { file, task: props.task, branch: repo.choice, base: repo.base_ref };
    },
    {
      equals: (a, b) =>
        a?.file === b?.file &&
        a?.task === b?.task &&
        a?.branch === b?.branch &&
        a?.base === b?.base,
    },
  );
  createEffect(comparisonFile, () => {
    setView(undefined);
    setProblem(undefined);
    setEditing(undefined);
  });
  createEffect(
    () => [comparisonFile(), changes.version()] as const,
    ([request]) => {
      if (!request) return;
      let current = true;
      const { file, task, branch } = request;
      import("./fileDiff")
        .then(({ loadFileDiff }) => loadFileDiff(api, task, file, branch))
        .then(
          (loaded) => {
            if (!current) return;
            setView(loaded);
            setProblem(undefined);
          },
          (error: unknown) => {
            if (!current) return;
            setView(undefined);
            setProblem(messageOf(error));
          },
        );
      return () => {
        current = false;
      };
    },
  );

  // Commenting.
  const commentLine = (line: DiffLine) => {
    const current = comparisonFile();
    if (!current) return;
    const { file, branch, base } = current;
    const anchor = { repo: file.repo, path: file.path, code: line.text, ...anchorOf(line) };
    if (line.kind !== "removed") return anchor;
    return { ...anchor, branch, base: base ?? undefined };
  };

  // Sending.
  const targets = () => reviewTargets(props.task, sessions.list());
  const chosen = (): ReviewTarget | undefined => {
    const stored = targets().find((t) => t.session === review().target());
    return stored ?? targets().find((t) => t.ready);
  };
  const [sending, setSending] = createSignal(false);
  const [sent, setSent] = createSignal<string | undefined>();
  const [sendProblem, setSendProblem] = createSignal<string | undefined>();
  const unsent = () => review().unsent().length;
  const sendLabel = () => {
    if (sending()) return "Sending…";
    if (unsent() > 0) return commentsLabel(unsent());
    const last = sent();
    return last === undefined ? "No comment to send" : `Sent to ${last}`;
  };
  const send = () => {
    const to = chosen();
    const comments = review().unsent();
    if (to === undefined || comments.length === 0 || sending()) return;
    setSending(true);
    setSendProblem(undefined);
    api.sendMessage(to.session, { text: reviewMessage(comments) }).then(
      () => {
        review().markSent(
          comments.map((c) => c.id),
          to.name,
        );
        setSent(to.name);
        setSending(false);
      },
      (error: unknown) => {
        setSendProblem(`Could not send to ${to.name}: ${messageOf(error)}`);
        setSending(false);
      },
    );
  };

  const SendTo = () => (
    <>
      {/* On a phone one agent needs no choice: the button says where the comments go. */}
      <Show when={targets().length > (desk() ? 0 : 1)}>
        <span class="text-muted">Send to</span>
        <For each={targets()}>
          {(option) => (
            <Button
              selected={chosen()?.session === option.session}
              disabled={!option.ready}
              onClick={() => review().setTarget(option.session)}
              class="max-w-60 truncate"
            >
              {option.name}
            </Button>
          )}
        </For>
      </Show>
      <Button
        variant="primary"
        disabled={sending() || unsent() === 0 || chosen()?.ready !== true}
        onClick={send}
      >
        {sendLabel()}
      </Button>
    </>
  );

  const Problems = () => (
    <For each={[changes.problem(), problem(), sendProblem()].filter((p) => p !== undefined)}>
      {(text) => (
        <p role="alert" class="m-0 px-4 py-2 text-small text-error">
          {text}
        </p>
      )}
    </For>
  );

  const comparison = () => repoOfTarget() ?? changes.list()?.find(unavailable);
  const diffStatus = () => {
    const repo = comparison();
    if (changes.problem() || problem() || (repo && unavailable(repo))) return;
    if (!changes.list() || repo?.pending || changed()) return "Loading…";
    return repo ? "This file has no change left." : "No change yet.";
  };
  const Diff = () => (
    <Show
      when={target() === undefined ? undefined : view()}
      fallback={<p class="m-0 px-4 py-3 text-muted">{diffStatus()}</p>}
    >
      {(shown) => (
        <Show
          when={
            shown().kind === "lines"
              ? (shown() as Extract<FileDiffView, { kind: "lines" }>)
              : undefined
          }
          fallback={
            <p class="m-0 px-4 py-3 text-muted">
              {(shown() as Extract<FileDiffView, { kind: "note" }>).text}
            </p>
          }
        >
          {(lines) => (
            <DiffLines
              rows={lines().rows}
              old={lines().old}
              new={lines().new}
              comments={(line) => {
                const where = commentLine(line);
                return where
                  ? review()
                      .comments()
                      .filter((comment) => sameLine(comment, where))
                  : [];
              }}
              editing={editing()}
              compact={!desk()}
              onPick={(line) => setEditing(anchorOf(line))}
              onCancel={() => setEditing(undefined)}
              onSave={(line, text) => {
                const where = commentLine(line);
                if (!where) return;
                review().write(where, text);
                setSent(undefined);
                setEditing(undefined);
              }}
              onDelete={(comment) => {
                review().remove(comment.id);
                setEditing(undefined);
              }}
            />
          )}
        </Show>
      )}
    </Show>
  );

  const hint = () =>
    desk()
      ? "Select a line to comment on it. Your comments stay here until you send them, all at once, to one agent."
      : "Tap a line to comment on it. Send all your comments at once.";

  return (
    <Show
      when={desk()}
      fallback={
        <div class="flex min-h-full flex-col">
          <Problems />
          <Show when={target()} fallback={<ChangesPanel task={props.task} />}>
            {(file) => (
              <>
                <div class="flex flex-wrap items-center gap-2 px-4 py-2">
                  <span class="min-w-0 flex-1 font-code text-mono break-all">
                    <PathLink target={editorTarget(file())}>
                      {file().repo}/{file().path}
                    </PathLink>
                  </span>
                  <Show when={changed()}>
                    {(entry) => <LineCounts added={entry().added} removed={entry().removed} />}
                  </Show>
                  <ChangesAgainst repo={repoOfTarget()} class="basis-full" />
                </div>
                <div class="pb-2">
                  <Diff />
                </div>
                <ChangesPanel task={props.task} />
              </>
            )}
          </Show>
          <Show when={target() !== undefined || unsent() > 0}>
            <div class="sticky bottom-0 mt-auto flex flex-col gap-2 border-t border-line bg-panel px-3 py-2">
              <span class="text-small text-muted">{hint()}</span>
              <div class="flex flex-wrap items-center gap-2 [&>button:last-child]:w-full">
                <SendTo />
              </div>
            </div>
          </Show>
        </div>
      }
    >
      <div class="flex h-full min-h-0 flex-col">
        <div class="flex flex-wrap items-center gap-2 border-b border-line px-4 py-2">
          <span class="min-w-0 flex-1 truncate font-code text-mono" title={target()?.path}>
            <Show when={target()}>
              {(file) => (
                <PathLink target={editorTarget(file())}>
                  {file().repo}/{file().path}
                </PathLink>
              )}
            </Show>
          </span>
          <ChangesAgainst repo={comparison()} />
          <SendTo />
        </div>
        <Problems />
        <div class="min-h-0 flex-1 overflow-y-auto py-2">
          <Diff />
        </div>
        <p class="m-0 border-t border-line px-4 py-2 text-muted">{hint()}</p>
      </div>
    </Show>
  );
}
