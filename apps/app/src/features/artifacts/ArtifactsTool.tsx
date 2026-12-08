import { artifactUrl } from "@calin/client/api/http";
import type { Artifact } from "@calin/client/gen/Artifact";
import type { SessionRepo } from "@calin/client/gen/SessionRepo";
import {
  createEffect,
  createSignal,
  For,
  Match,
  Show,
  Switch,
  untrack,
  useContext,
} from "solid-js";
import { href } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { Markdown } from "../flow/Markdown";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";
import { Icon } from "../../ui/Icon";
import { IconButton } from "../../ui/IconButton";
import { PathLink } from "../details/PathLink";
import { ArtifactView, useArtifactText } from "./ArtifactView";
import {
  artifactKey,
  artifactMeta,
  artifactName,
  artifactWhere,
  isPicture,
  KIND_LABEL,
} from "./model";
import { useTaskArtifacts } from "./useTaskArtifacts";

/** The place key (`ui.place`) that holds the artifact open at full size. */
const OPEN_ARTIFACT = "artifact";

/** How many lines of a document its card shows: enough to fill the box, not the whole file. */
const PREVIEW_LINES = 30;

/** The start of a document, small. */
function DocumentPreview(props: { artifact: Artifact }) {
  const { text, problem } = useArtifactText(() => props.artifact);
  const start = () => text()?.split("\n").slice(0, PREVIEW_LINES).join("\n");
  return (
    <div class="h-full w-full">
      <Show
        when={start()}
        fallback={
          <div class="flex h-full items-center justify-center text-small text-muted">
            {problem() === undefined ? "Loading…" : <Icon name="artifacts" size={32} />}
          </div>
        }
      >
        {(read) => (
          // Drawn at three quarters: more of the page in the same box.
          <div class="w-[133.4%] origin-top-left scale-75 px-4 py-3">
            <Markdown text={read()} />
          </div>
        )}
      </Show>
    </div>
  );
}

/** What the artifact looks like, in a box of the card; a click opens it at full size. */
function Preview(props: { artifact: Artifact; onOpen: () => void }) {
  const url = () =>
    artifactUrl(
      props.artifact.session_id,
      props.artifact.session_repo_id ?? undefined,
      props.artifact.path,
    );
  return (
    // Not a button: a frame cannot sit in one. "Open full size" below is the keyboard's way in.
    <div
      data-part="preview"
      onClick={() => props.onOpen()}
      class="relative h-40 cursor-pointer overflow-hidden rounded-small border border-line bg-window hover:border-accent"
    >
      {/* Nothing inside takes the pointer: the click is the box's. */}
      <div class="pointer-events-none h-full w-full">
        <Switch>
          <Match when={isPicture(props.artifact.kind)}>
            <div class="flex h-full items-center justify-center">
              <img src={url()} alt="" loading="lazy" class="max-h-full max-w-full object-contain" />
            </div>
          </Match>
          <Match when={props.artifact.kind === "html"}>
            {/* The page at a quarter of its size, sandboxed as at full size (ArtifactView.tsx). */}
            <iframe
              src={url()}
              title=""
              tabindex={-1}
              loading="lazy"
              sandbox="allow-scripts"
              referrerpolicy="no-referrer"
              class="h-[400%] w-[400%] origin-top-left scale-25 border-0 bg-white"
            />
          </Match>
          <Match when={props.artifact.kind === "markdown"}>
            <DocumentPreview artifact={props.artifact} />
          </Match>
        </Switch>
      </div>
      {/* A document goes on under the box: it fades out instead of being cut. */}
      <Show when={props.artifact.kind === "markdown"}>
        <div class="pointer-events-none absolute inset-x-0 bottom-0 h-10 bg-linear-to-b from-transparent to-window" />
      </Show>
    </div>
  );
}

/** The artifact's path, with the editor links once its repo's worktree is known. */
function ArtifactPath(props: { artifact: Artifact; root: string | undefined }) {
  return (
    <Show when={props.root} fallback={artifactWhere(props.artifact)}>
      {(root) => (
        <PathLink target={{ path: props.artifact.path, root: root() }}>
          {artifactWhere(props.artifact)}
        </PathLink>
      )}
    </Show>
  );
}

/**
 * The Artifacts tool: what the task and the sessions it dispatched produced, however it was
 * written (a skill's shell command included), as cards; one opens at full size.
 */
export function ArtifactsTool(props: { task: string }) {
  const artifacts = useTaskArtifacts(() => props.task);
  // The open artifact is part of the user's place in the task: kept, and open again on return.
  const { ui } = useContext(AppDataContext);
  const [open, show] = createSignal(
    ui.place(
      untrack(() => props.task),
      OPEN_ARTIFACT,
    ),
  );
  const setOpen = (key: string | undefined) => {
    show(key);
    ui.setPlace(props.task, OPEN_ARTIFACT, key);
  };
  // A session's detail is read once for all its artifacts; its repos give the worktree roots.
  const { api } = useContext(AppDataContext);
  const [repos, setRepos] = createSignal<Readonly<Record<string, readonly SessionRepo[]>>>({});
  const asked = new Set<string>();
  createEffect(
    () => (artifacts.list() ?? []).map((one) => one.session_id),
    (ids) => {
      for (const id of ids) {
        if (asked.has(id)) continue;
        asked.add(id);
        api.getSession(id).then(
          (detail) => setRepos((was) => ({ ...was, [id]: detail.repos })),
          () => asked.delete(id),
        );
      }
    },
  );
  // A work folder has no repo and the server does not tell where it is: its path stays text.
  const rootOf = (one: Artifact): string | undefined =>
    one.session_repo_id === null
      ? undefined
      : repos()[one.session_id]?.find((repo) => repo.id === one.session_repo_id)?.path;
  // Who made each artifact: the lead of its session, whose conversation the card links to.
  const [leads, setLeads] = createSignal<Readonly<Record<string, string>>>({});
  createEffect(
    () => ({ task: props.task, sessions: (artifacts.list() ?? []).map((one) => one.session_id) }),
    ({ task, sessions }) => {
      if (sessions.every((id) => untrack(leads)[id] !== undefined)) return;
      api.getTeam(task).then(
        (team) =>
          setLeads(
            Object.fromEntries(
              team.flatMap((member) =>
                member.agent_id === null ? [] : [[member.session_id, member.agent_id]],
              ),
            ),
          ),
        () => undefined,
      );
    },
  );
  const agentOf = (one: Artifact): string | undefined => leads()[one.session_id];
  const opened = () => (artifacts.list() ?? []).find((one) => artifactKey(one) === open());
  return (
    <div class="p-4">
      {/* The list is read when a session's status changes, not on every event: Refresh reads it now. */}
      <div class="mb-4 flex justify-end">
        <Button onClick={artifacts.refresh}>Refresh</Button>
      </div>
      <Show
        when={(artifacts.list() ?? []).length > 0}
        fallback={
          <p class="text-muted">
            {artifacts.problem() ??
              (artifacts.list() === undefined
                ? "Loading…"
                : "Nothing produced yet. Pages, diagrams, images and documents the task writes show here.")}
          </p>
        }
      >
        <ul class="m-0 grid list-none grid-cols-1 gap-4 p-0 desk:grid-cols-2">
          <For each={artifacts.list()}>
            {(artifact) => (
              <li class="flex min-w-0 flex-col gap-3 rounded-box border border-line bg-card p-4">
                <div class="min-w-0">
                  <div class="font-medium break-words">{artifactName(artifact)}</div>
                  <div class="text-small wrap-anywhere text-muted" title={artifactMeta(artifact)}>
                    {KIND_LABEL[artifact.kind]} ·{" "}
                    <ArtifactPath artifact={artifact} root={rootOf(artifact)} /> · by{" "}
                    {artifact.session_title}
                  </div>
                </div>
                <Preview artifact={artifact} onOpen={() => setOpen(artifactKey(artifact))} />
                <div class="flex items-center justify-between gap-2">
                  <Button onClick={() => setOpen(artifactKey(artifact))}>Open full size</Button>
                  {/* Bottom right: to the conversation of the agent that made it, named on hover. */}
                  <Show when={agentOf(artifact)}>
                    {(agent) => (
                      <IconButton
                        icon="goToAgent"
                        label={`Open the conversation of ${artifact.session_title}`}
                        tooltip={artifact.session_title}
                        tooltipPlacement="above"
                        href={href({
                          view: "task",
                          task: props.task,
                          tool: "flow",
                          panel: "info",
                          agent: agent(),
                        })}
                      />
                    )}
                  </Show>
                </div>
              </li>
            )}
          </For>
        </ul>
      </Show>
      <Dialog
        open={opened() !== undefined}
        label="Artifact, full size"
        onClose={() => setOpen(undefined)}
        class="h-full max-w-6xl!"
      >
        <Show when={opened()}>
          {(artifact) => (
            <>
              <div class="flex flex-none flex-wrap items-center gap-2">
                <span class="font-semibold break-words">{artifactName(artifact())}</span>
                <span class="text-small text-muted">{KIND_LABEL[artifact().kind]}</span>
                <span class="text-small text-muted">
                  <ArtifactPath artifact={artifact()} root={rootOf(artifact())} />
                </span>
                <span class="flex-1" />
                <Button onClick={() => setOpen(undefined)}>Close</Button>
              </div>
              <ArtifactView artifact={artifact()} />
            </>
          )}
        </Show>
      </Dialog>
    </div>
  );
}
