import { useNavigate } from "@solidjs/router";
import type { ChangeStatus } from "@calin/client/gen/ChangeStatus";
import type { SessionRepo } from "@calin/client/gen/SessionRepo";
import { createEffect, createMemo, createSignal, For, Show, useContext } from "solid-js";
import { href } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { FormFactorContext } from "../../app/formFactor";
import { useSessionDetail } from "../../app/sessionDetail";
import { useAddress } from "../../app/useAddress";
import { Button } from "../../ui/Button";
import { IconButton } from "../../ui/IconButton";
import { fileParam, readFileParam, type FileTarget } from "../changes/changes";
import { TaskChangesContext } from "../changes/useTaskChanges";
import { OpenIn } from "../details/OpenIn";
import { Markdown } from "../flow/Markdown";
import { bufferKey, createBuffers, isDirty, type Buffer } from "./buffers";
import type { EditorHandle } from "./codemirror";
import { dirKey, FileTree } from "./FileTree";

const nameOf = (path: string): string => path.slice(path.lastIndexOf("/") + 1);

export const isMarkdown = (path: string): boolean => /\.(md|markdown)$/i.test(path);

/** What the tab bar says about the open file. */
function statusWords(buffer: Buffer): string {
  if (buffer.saving) return "Saving…";
  if (buffer.readOnly) return "Read only";
  if (buffer.load !== "text") return "";
  return isDirty(buffer) ? "Not saved" : "Saved";
}

/**
 * The Editor tool: the task's worktrees as a tree on the left, open files as tabs, CodeMirror
 * in GapStyle colours. A save sends the hash the text started from, so a file an agent changed
 * meanwhile is never overwritten without the user choosing to.
 */
export function EditorTool(props: { task: string }) {
  const { api } = useContext(AppDataContext);
  const { desk } = useContext(FormFactorContext);
  const address = useAddress();
  const navigate = useNavigate();
  const session = useSessionDetail(() => props.task);
  const changes = useContext(TaskChangesContext);
  const repos = () => session.detail()?.repos ?? [];
  const buffers = createMemo(() => createBuffers(api, props.task));

  const target = createMemo(
    () => {
      const here = address();
      return readFileParam(here.view === "task" ? here.file : undefined, repos());
    },
    { equals: (a, b) => a?.sessionRepoId === b?.sessionRepoId && a?.path === b?.path },
  );
  createEffect(
    () => {
      const file = target();
      // A repo attached `read` refuses every write (proto/api.go): its files open read only.
      const readOnly = repos().some(
        (repo) => repo.id === file?.sessionRepoId && repo.mode === "read",
      );
      return { buffers: buffers(), target: file, readOnly };
    },
    (now) => {
      if (now.target !== undefined) now.buffers.open(now.target, now.readOnly);
    },
  );
  const fileInEditor = (file: FileTarget) => ({
    path: file.path,
    root: repos().find((repo) => repo.id === file.sessionRepoId)?.path,
  });
  const activeKey = () => {
    const file = target();
    return file === undefined ? undefined : bufferKey(file);
  };
  const active = () =>
    buffers()
      .list()
      .find((buffer) => buffer.key === activeKey());

  const [previewed, setPreviewed] = createSignal<ReadonlySet<string>>(new Set());
  const previewing = () => {
    const buffer = active();
    return buffer !== undefined && buffer.load === "text" && previewed().has(buffer.key);
  };
  const togglePreview = (key: string) =>
    setPreviewed((now) => {
      const next = new Set(now);
      if (!next.delete(key)) next.add(key);
      return next;
    });

  const changed = createMemo(() => {
    const marks = new Map<string, ChangeStatus>();
    for (const repo of changes.list() ?? [])
      for (const file of repo.files)
        marks.set(dirKey(repo.session_repo_id, file.path), file.status);
    return marks;
  });
  const fileHref = (repo: string, path: string | undefined) =>
    href({
      view: "task",
      task: props.task,
      tool: "editor",
      panel: (() => {
        const here = address();
        return here.view === "task" ? here.panel : "info";
      })(),
      file: path === undefined ? undefined : fileParam({ repo, path }),
    });
  const openFile = (repo: SessionRepo, path: string) => navigate(fileHref(repo.name, path));
  const close = (buffer: Buffer) => {
    if (isDirty(buffer) && !window.confirm(`Close ${nameOf(buffer.target.path)} without saving?`))
      return;
    const rest = buffers()
      .list()
      .filter((other) => other.key !== buffer.key);
    buffers().close(buffer.key);
    if (buffer.key !== activeKey()) return;
    const next = rest.at(-1);
    navigate(fileHref(next?.target.repo ?? "", next?.target.path), { replace: true });
  };

  // The editor of the open file: built when a file shows, given new text when it is reloaded.
  let host: HTMLDivElement | undefined;
  let editor: { key: string; revision: number; handle: EditorHandle } | undefined;
  // Built again only when another file shows, not at each keystroke.
  const shownEditor = createMemo(
    () => {
      const buffer = active();
      return buffer === undefined || buffer.load !== "text"
        ? undefined
        : { key: buffer.key, readOnly: buffer.readOnly, wrap: !desk(), buffers: buffers() };
    },
    {
      equals: (a, b) =>
        a?.key === b?.key &&
        a?.readOnly === b?.readOnly &&
        a?.wrap === b?.wrap &&
        a?.buffers === b?.buffers,
    },
  );
  createEffect(shownEditor, (shown) => {
    if (shown === undefined || host === undefined) return;
    let gone = false;
    const parent = host;
    void import("./codemirror").then(({ createEditor }) => {
      const buffer = shown.buffers.list().find((open) => open.key === shown.key);
      if (gone || buffer === undefined) return;
      parent.replaceChildren();
      editor = {
        key: buffer.key,
        revision: buffer.revision,
        handle: createEditor(parent, {
          label: `Editing ${buffer.target.repo}/${buffer.target.path}`,
          path: buffer.target.path,
          text: buffer.text,
          readOnly: shown.readOnly,
          wrap: shown.wrap,
          onChange: (text) => shown.buffers.edit(shown.key, text),
          onSave: () => void shown.buffers.save(shown.key),
        }),
      };
    });
    return () => {
      gone = true;
      editor?.handle.destroy();
      editor = undefined;
    };
  });
  createEffect(
    () => {
      const buffer = active();
      return buffer === undefined
        ? undefined
        : { key: buffer.key, revision: buffer.revision, text: buffer.text };
    },
    (now) => {
      if (now === undefined || editor === undefined || editor.key !== now.key) return;
      if (editor.revision === now.revision) return;
      editor.revision = now.revision;
      editor.handle.setText(now.text);
    },
  );

  const Tabs = () => (
    <div class="flex min-w-0 flex-wrap items-center border-b border-line">
      <Show when={!desk()}>
        <a href={fileHref("", undefined)} class="flex min-h-11 items-center px-3 text-accent">
          Files
        </a>
      </Show>
      <div role="tablist" aria-label="Open files" class="flex min-w-0 flex-wrap">
        <For each={buffers().list()}>
          {(buffer) => (
            <span
              class={[
                "flex items-center",
                buffer.key === activeKey()
                  ? "text-text shadow-[inset_0_-2px_0_var(--c-accent)]"
                  : "text-muted hover:text-text",
              ]}
            >
              <a
                role="tab"
                aria-selected={buffer.key === activeKey() ? "true" : "false"}
                href={fileHref(buffer.target.repo, buffer.target.path)}
                class="flex min-h-11 items-center py-2 pl-3 font-code text-mono text-current desk:min-h-0"
                title={`${buffer.target.repo}/${buffer.target.path}`}
              >
                {nameOf(buffer.target.path)}
                <Show when={isDirty(buffer)}>
                  <span aria-label="not saved"> •</span>
                </Show>
              </a>
              <IconButton
                icon="close"
                size={14}
                label={`Close ${nameOf(buffer.target.path)}`}
                onClick={() => close(buffer)}
              />
            </span>
          )}
        </For>
      </div>
      <span class="flex-1" />
      <Show when={active()}>
        {(buffer) => (
          <span class="flex flex-wrap items-center gap-2 px-3 py-1">
            <span class="text-small text-muted">{statusWords(buffer())}</span>
            <Show when={buffer().load === "text" && isMarkdown(buffer().target.path)}>
              <IconButton
                icon="preview"
                variant="boxed"
                label="Preview Markdown"
                pressed={previewing()}
                onClick={() => togglePreview(buffer().key)}
              />
            </Show>
            <Show when={!buffer().readOnly && buffer().load === "text"}>
              <Button
                size="small"
                disabled={!isDirty(buffer()) || buffer().saving}
                onClick={() => void buffers().save(buffer().key)}
              >
                Save
              </Button>
            </Show>
            <OpenIn editor="zed" target={fileInEditor(buffer().target)} />
            <OpenIn editor="vscode" target={fileInEditor(buffer().target)} />
          </span>
        )}
      </Show>
    </div>
  );

  const Notice = () => (
    <Show when={active()?.notice}>
      {(notice) => (
        <div
          role="alert"
          class="flex flex-wrap items-center gap-2 border-b border-line bg-card px-4 py-2 text-small"
        >
          <span
            class={["min-w-0 flex-1", notice().kind === "changed" ? "text-question" : "text-error"]}
          >
            {notice().message}
          </span>
          <Show
            when={notice().kind === "changed"}
            fallback={
              <Button size="small" onClick={() => buffers().dismiss(activeKey() ?? "")}>
                Dismiss
              </Button>
            }
          >
            <Button size="small" onClick={() => void buffers().reload(activeKey() ?? "")}>
              Reload from disk
            </Button>
            <Button size="small" onClick={() => void buffers().overwrite(activeKey() ?? "")}>
              Overwrite
            </Button>
          </Show>
        </div>
      )}
    </Show>
  );

  const Pane = () => (
    <>
      <Show when={active()?.load === "loading"}>
        <p class="m-0 px-4 py-3 text-muted">Loading…</p>
      </Show>
      <Show
        when={(() => {
          const load = active()?.load;
          return typeof load === "object" ? load.why : undefined;
        })()}
      >
        {(why) => <p class="m-0 px-4 py-3 text-muted">{why()}</p>}
      </Show>
      <Show when={target() === undefined && desk()}>
        <p class="m-0 px-4 py-3 text-muted">Pick a file in the tree to open it.</p>
      </Show>
      <div
        ref={(element) => (host = element)}
        class={[
          "min-h-0 flex-1 overflow-hidden",
          { hidden: active()?.load !== "text" || previewing(), "min-h-[60vh]": !desk() },
        ]}
      />
      <Show when={previewing()}>
        <div data-part="markdown-preview" class="min-h-0 flex-1 overflow-y-auto px-4 py-3">
          <Markdown text={active()?.text ?? ""} look="document" />
        </div>
      </Show>
    </>
  );

  const Tree = () => (
    <FileTree
      task={props.task}
      api={api}
      repos={repos()}
      changed={changed()}
      reveal={(() => {
        const file = target();
        return file === undefined ? undefined : { repo: file.sessionRepoId, path: file.path };
      })()}
      onOpen={openFile}
    />
  );

  return (
    <div class="flex h-full min-h-0 flex-col">
      <Show when={session.problem()}>
        {(text) => (
          <p role="alert" class="m-0 px-4 py-2 text-small text-error">
            Could not read the task: {text()}
          </p>
        )}
      </Show>
      <Show
        when={desk()}
        fallback={
          <Show when={target() !== undefined} fallback={<Tree />}>
            <Tabs />
            <Notice />
            <Pane />
          </Show>
        }
      >
        <div class="flex min-h-0 flex-1">
          <div class="w-54 flex-none overflow-y-auto border-r border-line">
            <Tree />
          </div>
          <div class="flex min-w-0 flex-1 flex-col">
            <Tabs />
            <Notice />
            <Pane />
          </div>
        </div>
      </Show>
    </div>
  );
}
