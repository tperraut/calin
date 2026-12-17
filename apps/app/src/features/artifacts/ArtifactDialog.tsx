import type { Artifact } from "@calin/client/gen/Artifact";
import { Show } from "solid-js";
import { href } from "../../app/address";
import type { useSessionRepos } from "../../app/sessionDetail";
import { FullSizeDialog } from "../../ui/FullSizeDialog";
import { IconButton } from "../../ui/IconButton";
import { PathLink } from "../details/PathLink";
import { ArtifactView } from "./ArtifactView";
import { artifactKey, artifactName, artifactWhere, KIND_LABEL } from "./model";

type ArtifactLocation = { artifact: Artifact; reposOf: ReturnType<typeof useSessionRepos> };

export function OpenInNewTab(props: { task: string; artifact: Artifact }) {
  return (
    <Show when={props.artifact.kind === "html"}>
      <IconButton
        icon="openExternal"
        label="Open in new tab"
        external
        href={href({ view: "artifact", task: props.task, open: artifactKey(props.artifact) })}
      />
    </Show>
  );
}

export function ArtifactPath(props: ArtifactLocation) {
  const root = () =>
    props.artifact.session_repo_id === null
      ? undefined
      : props
          .reposOf(props.artifact.session_id)
          ?.find((repo) => repo.id === props.artifact.session_repo_id)?.path;
  return (
    <Show when={root()} fallback={artifactWhere(props.artifact)}>
      {(root) => (
        <PathLink target={{ path: props.artifact.path, root: root() }}>
          {artifactWhere(props.artifact)}
        </PathLink>
      )}
    </Show>
  );
}

export function ArtifactDialog(props: ArtifactLocation & { task: string; onClose: () => void }) {
  return (
    <FullSizeDialog
      open
      label="Artifact, full size"
      onClose={props.onClose}
      title={artifactName(props.artifact)}
      actions={<OpenInNewTab task={props.task} artifact={props.artifact} />}
      meta={
        <>
          <span class="text-small text-muted">{KIND_LABEL[props.artifact.kind]}</span>
          <span class="text-small text-muted">
            <ArtifactPath artifact={props.artifact} reposOf={props.reposOf} />
          </span>
        </>
      }
    >
      <ArtifactView artifact={props.artifact} />
    </FullSizeDialog>
  );
}
