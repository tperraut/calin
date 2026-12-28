import { attachmentUrl } from "@calin/client/api/http";
import type { SessionRepo } from "@calin/client/gen/SessionRepo";
import { sizeWords } from "@calin/client/sizes";
import { createEffect, createSignal, For, Show, useContext } from "solid-js";
import { href } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { useSessionDetail } from "../../app/sessionDetail";
import { Button } from "../../ui/Button";
import { Icon } from "../../ui/Icon";
import { IconButton } from "../../ui/IconButton";
import { Row } from "../../ui/Row";
import { Section } from "../../ui/Section";
import { AttachChips } from "../attach/Attach";
import { createStaging } from "../attach/staging";
import { useTaskAttachments } from "./attachments";
import { OpenIn } from "./OpenIn";
import { createFollowUp } from "../flow/FollowUp";

/** A worktree as the user knows it: from its repo's name, not from the root of the disk. */
export function worktreeLabel(repo: Pick<SessionRepo, "name" | "path">): string {
  const at = repo.path.indexOf("/.worktrees/");
  return at < 0 ? repo.path : `${repo.name}${repo.path.slice(at)}`;
}

/**
 * The right panel's Files tab: the task's worktrees, each with a way into it (the Editor, Zed,
 * VS Code, a terminal), then the files attached to the task and a way to attach another.
 */
export function FilesPanel(props: { task: string }) {
  const { api, ui } = useContext(AppDataContext);
  const followUp = createFollowUp(api, () => props.task);
  const session = useSessionDetail(() => props.task);
  const attachments = useTaskAttachments(() => props.task);
  const staging = createStaging(api);
  createEffect(
    () => props.task,
    () => staging.discard(),
  );
  const [attaching, setAttaching] = createSignal(false);
  const [problem, setProblem] = createSignal<string | undefined>();
  let picker: HTMLInputElement | undefined;

  const toolHref = (tool: "editor" | "terminal", repo: string) =>
    href({
      view: "task",
      task: props.task,
      tool,
      panel: "files",
      ...(tool === "terminal" ? { repo } : {}),
    });

  // A file is given to the planner with a message of its own: the server keeps an upload only
  // once a message names it (workspace spec, section 1).
  const attach = async (files?: readonly File[]) => {
    if (attaching() || files?.length === 0) return;
    const task = props.task;
    setAttaching(true);
    setProblem(undefined);
    try {
      let ids = staging.ids();
      if (files) {
        const uploads = await Promise.all(
          files.map((file) => api.uploadAttachment(file.name, file)),
        );
        if (task !== props.task) {
          for (const file of uploads) void api.forgetAttachment(file.id).catch(() => undefined);
          return;
        }
        staging.restore(uploads);
        ids = uploads.map((file) => file.id);
      }
      const accepted = await followUp.send(task, { text: "", attachments: ids });
      if (accepted) staging.clear();
    } catch (error) {
      setProblem(`Could not attach: ${messageOf(error)}`);
    } finally {
      setAttaching(false);
    }
  };

  return (
    <div class="py-1">
      <followUp.Prompt />
      <Show when={session.problem()}>
        {(text) => (
          <p role="alert" class="m-0 px-4 py-2 text-small text-error">
            Could not read the task: {text()}
          </p>
        )}
      </Show>
      <Section
        title="Worktrees of this task"
        open={!ui.isFolded("files:worktrees")}
        onToggle={() => ui.toggleFold("files:worktrees")}
      >
        <Show when={session.detail()?.repos.length === 0}>
          <Row>
            <span class="text-muted">No repo yet</span>
          </Row>
        </Show>
        <For each={session.detail()?.repos ?? []}>
          {(repo, at) => (
            <div
              class={[
                "flex flex-col gap-2 bg-panel px-3 py-3 desk:py-2",
                { "border-t border-divider": at() > 0 },
              ]}
            >
              <a
                href={toolHref("editor", repo.name)}
                class="font-code text-mono break-all"
                title={repo.path}
              >
                {worktreeLabel(repo)}
              </a>
              <span class="flex flex-wrap gap-2">
                <OpenIn editor="zed" target={{ path: repo.path }} />
                <OpenIn editor="vscode" target={{ path: repo.path }} />
                <IconButton
                  icon="terminal"
                  variant="boxed"
                  size={14}
                  label="Open a terminal in this worktree"
                  tooltip="Terminal in this worktree"
                  href={toolHref("terminal", repo.name)}
                />
              </span>
            </div>
          )}
        </For>
      </Section>
      <Section
        title="Attached"
        count={attachments().length}
        open={!ui.isFolded("files:attached")}
        onToggle={() => ui.toggleFold("files:attached")}
      >
        <For each={attachments()}>
          {(file) => (
            <Row>
              <a
                href={attachmentUrl(props.task, file.id)}
                target="_blank"
                rel="noopener"
                class="min-w-0 flex-1 truncate"
              >
                {file.name}
              </a>
              <span class="flex-none text-small text-muted">{sizeWords(file.size)}</span>
            </Row>
          )}
        </For>
        <Show when={problem()}>
          {(text) => (
            <p role="alert" class="m-0 bg-panel px-3 py-2 text-small text-error">
              {text()}
            </p>
          )}
        </Show>
        <Show when={!attaching() && staging.items().length > 0}>
          <div class="flex flex-col items-start gap-2 px-3 py-2">
            <span class="text-small text-muted">Not sent</span>
            <AttachChips staging={staging} />
            <Button size="small" onClick={() => void attach()}>
              Send again
            </Button>
          </div>
        </Show>
        <Row>
          <input
            ref={(element) => (picker = element)}
            type="file"
            multiple
            class="sr-only"
            tabindex="-1"
            aria-hidden="true"
            onChange={(event) => {
              void attach(Array.from(event.currentTarget.files ?? []));
              // The same file can be picked again.
              event.currentTarget.value = "";
            }}
          />
          <Button
            size="small"
            disabled={attaching() || staging.items().length > 0}
            onClick={() => picker?.click()}
          >
            <Icon name="attach" size={14} />
            {attaching() ? "Attaching…" : "Attach a file"}
          </Button>
        </Row>
      </Section>
    </div>
  );
}
