import { artifactUrl } from "@calin/client/api/http";
import type { Artifact } from "@calin/client/gen/Artifact";
import { createSignal, For, Show, untrack, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";
import { Icon } from "../../ui/Icon";
import { ArtifactView } from "./ArtifactView";
import { artifactKey, artifactMeta, artifactName, isPicture, KIND_LABEL } from "./model";
import { useTaskArtifacts } from "./useTaskArtifacts";

/** The place key (`ui.place`) that holds the artifact open at full size. */
const OPEN_ARTIFACT = "artifact";

function Preview(props: { artifact: Artifact }) {
  return (
    <div class="flex h-40 items-center justify-center overflow-hidden rounded-small border border-dashed border-line text-muted">
      <Show when={isPicture(props.artifact.kind)} fallback={<Icon name="artifacts" size={32} />}>
        <img
          src={artifactUrl(
            props.artifact.session_id,
            props.artifact.session_repo_id ?? undefined,
            props.artifact.path,
          )}
          alt=""
          loading="lazy"
          class="max-h-full max-w-full object-contain"
        />
      </Show>
    </div>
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
                  <div class="text-small break-words text-muted">{artifactMeta(artifact)}</div>
                </div>
                <Preview artifact={artifact} />
                <div>
                  <Button onClick={() => setOpen(artifactKey(artifact))}>Open full size</Button>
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
