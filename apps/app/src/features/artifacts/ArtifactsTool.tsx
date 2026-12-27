import { artifactUrl } from "@calin/client/api/http";
import type { Artifact } from "@calin/client/gen/Artifact";
import {
  createEffect,
  createMemo,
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
import { useSessionRepos } from "../../app/sessionDetail";
import { Markdown } from "../flow/Markdown";
import { useSessionView } from "../flow/useSessionView";
import { Button } from "../../ui/Button";
import { Icon } from "../../ui/Icon";
import { IconButton } from "../../ui/IconButton";
import { Section } from "../../ui/Section";
import { ArtifactDialog, ArtifactPath, OpenInNewTab } from "./ArtifactDialog";
import { useArtifactText } from "./ArtifactView";
import {
  ARTIFACT_ORDERS,
  artifactCards,
  artifactGroups,
  artifactKey,
  artifactMeta,
  artifactName,
  GROUP_LIMIT,
  isPicture,
  KIND_LABEL,
  plannerRecap,
  successfulTurn,
  type ArtifactOrder,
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

function LimitNote(props: { group: readonly Artifact[] }) {
  return (
    <Show when={props.group.length >= GROUP_LIMIT}>
      <p class="mb-4 text-small text-muted">Only the {GROUP_LIMIT} most recent files are shown.</p>
    </Show>
  );
}

/**
 * The Artifacts tool: what the task and the sessions it dispatched produced, however it was
 * written (a skill's shell command included), as cards; one opens at full size. The files that are
 * not for the user sit in a folded section below.
 */
export function ArtifactsTool(props: { task: string }) {
  const artifacts = useTaskArtifacts(() => props.task);
  const list = createMemo(() => artifacts.list() ?? []);
  const [query, setQuery] = createSignal("");
  const [order, setOrder] = createSignal<ArtifactOrder>("newest");
  const planner = useSessionView(() => (order() === "value" ? props.task : undefined));
  const recap = createMemo(() => (planner.caughtUp() ? plannerRecap(planner.view()) : ""));
  createEffect(
    () => planner.hasOlder() && successfulTurn.has(planner.view().status) && !recap(),
    (missing) => {
      if (missing) void planner.loadOlder();
    },
  );
  // The open artifact is part of the user's place in the task: kept, and open again on return.
  const { api, ui } = useContext(AppDataContext);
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
  const sessionIds = createMemo(() => list().map((one) => one.session_id));
  const reposOf = useSessionRepos(sessionIds);
  const groups = createMemo(() => artifactGroups(list()));
  const shown = createMemo(() =>
    artifactGroups(artifactCards(list(), query(), order(), recap(), reposOf)),
  );
  const [otherOpenIn, setOtherOpenIn] = createSignal<string>();
  const otherOpen = () => otherOpenIn() === props.task;
  const otherCount = () => {
    const total = groups().other.length;
    return query().trim() ? `${shown().other.length} of ${total}` : total;
  };
  // Who made each artifact: the lead of its session, whose conversation the card links to.
  const [leads, setLeads] = createSignal<Readonly<Record<string, string>>>({});
  createEffect(
    () => ({ task: props.task, ids: sessionIds() }),
    ({ task, ids }) => {
      if (ids.every((id) => untrack(leads)[id] !== undefined)) return;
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
  const cardGrid = (cards: () => readonly Artifact[]) => (
    <ul class="m-0 grid list-none grid-cols-1 gap-4 p-0 desk:grid-cols-2">
      <For each={cards()}>
        {(artifact) => (
          <li
            aria-label={artifactName(artifact)}
            class="flex min-w-0 flex-col gap-3 rounded-box border border-line bg-card p-4"
          >
            <div class="min-w-0">
              <div class="font-medium break-words">{artifactName(artifact)}</div>
              <div class="text-small wrap-anywhere text-muted" title={artifactMeta(artifact)}>
                {KIND_LABEL[artifact.kind]} · <ArtifactPath artifact={artifact} reposOf={reposOf} />{" "}
                · by {artifact.session_title}
              </div>
            </div>
            <Preview artifact={artifact} onOpen={() => setOpen(artifactKey(artifact))} />
            <div class="flex flex-wrap items-center gap-2">
              <Button onClick={() => setOpen(artifactKey(artifact))}>Open full size</Button>
              <OpenInNewTab task={props.task} artifact={artifact} />
              {/* Bottom right: to the conversation of the agent that made it, named on hover. */}
              <Show when={agentOf(artifact)}>
                {(agent) => (
                  <IconButton
                    icon="goToAgent"
                    class="ml-auto"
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
  );
  return (
    <div class="p-4">
      <div class="mb-4 flex flex-wrap items-stretch justify-end gap-2">
        <input
          type="search"
          aria-label="Search artifacts"
          placeholder="Search artifacts"
          class="min-h-11 min-w-0 grow basis-48 rounded-box border border-line bg-panel px-3 text-body text-text placeholder:text-disabled desk:min-h-0"
          value={query()}
          onInput={(event) => setQuery(event.currentTarget.value)}
        />
        <label class="flex items-center gap-2 text-small text-muted">
          Sort by
          <select
            aria-label="Sort by"
            class="min-h-11 cursor-pointer self-stretch rounded-box border border-line bg-panel px-2 text-body text-text desk:min-h-0"
            onChange={(event) => {
              setOrder(ARTIFACT_ORDERS[event.currentTarget.selectedIndex]);
            }}
          >
            <For each={ARTIFACT_ORDERS}>
              {(choice) => (
                <option value={choice}>{choice[0].toUpperCase() + choice.slice(1)}</option>
              )}
            </For>
          </select>
        </label>
        <Button onClick={artifacts.refresh}>Refresh</Button>
      </div>
      <Show
        when={list().length > 0}
        fallback={
          <p class="text-muted">
            {artifacts.problem() ??
              (artifacts.list() === undefined
                ? "Loading…"
                : "Nothing produced yet. Pages, diagrams, images and documents the task writes show here.")}
          </p>
        }
      >
        <Show when={groups().forUser.length === 0}>
          <p class="text-muted">
            No file for you to open yet. The other files the agents wrote are below.
          </p>
        </Show>
        <LimitNote group={groups().forUser} />
        {cardGrid(() => shown().forUser)}
        <Show when={query().trim() && shown().forUser.length === 0}>
          <p role="status" class="text-muted">
            No matching artifacts.
          </p>
        </Show>
        <Show when={groups().other.length > 0}>
          <Show when={query().trim() && shown().other.length > 0 && !otherOpen()}>
            <p role="status" class="mt-4 text-muted">
              {shown().other.length === 1
                ? "1 other file matches."
                : `${shown().other.length} other files match.`}
            </p>
          </Show>
          <div class="-mx-3 mt-4 desk:-mx-2">
            <Section
              title="Other files"
              class="[&>button]:min-h-11 desk:[&>button]:min-h-0"
              count={otherCount()}
              open={otherOpen()}
              onToggle={() => setOtherOpenIn(otherOpen() ? undefined : props.task)}
            >
              <div class="p-4">
                <LimitNote group={groups().other} />
                {cardGrid(() => shown().other)}
                <Show when={shown().other.length === 0}>
                  <p class="text-muted">No matching files.</p>
                </Show>
              </div>
            </Section>
          </div>
        </Show>
      </Show>
      <Show when={artifacts.byKey(open())}>
        {(artifact) => (
          <ArtifactDialog
            task={props.task}
            artifact={artifact()}
            reposOf={reposOf}
            onClose={() => setOpen(undefined)}
          />
        )}
      </Show>
    </div>
  );
}
