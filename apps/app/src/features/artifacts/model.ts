// What the Artifacts tool and the Info panel say about an artifact. Pure.
import type { Artifact } from "@calin/client/gen/Artifact";
import type { ArtifactKind } from "@calin/client/gen/ArtifactKind";
import type { Session } from "@calin/client/gen/Session";

/** How each kind is named to the user. */
export const KIND_LABEL: Record<ArtifactKind, string> = {
  markdown: "Document",
  html: "Page",
  svg: "Diagram",
  image: "Image",
};

/** The file name: what the card is called. */
export const artifactName = (artifact: Artifact): string => artifact.path.split("/").pop() ?? "";

/** Where it is, then who made it: `Page · api/.archify/x/x.html · by Fix the login`. */
export function artifactMeta(artifact: Artifact): string {
  return `${KIND_LABEL[artifact.kind]} · ${artifactWhere(artifact)} · by ${artifact.session_title}`;
}

/** Its path as the user reads it: under its repo's name, or alone in a work folder. */
export const artifactWhere = (artifact: Artifact): string =>
  artifact.repo === null ? artifact.path : `${artifact.repo}/${artifact.path}`;

/** One artifact among the task's: the session, the repo (none for the work folder) and the path. */
export const artifactKey = (artifact: Artifact): string =>
  `${artifact.session_id}|${artifact.session_repo_id ?? ""}|${artifact.path}`;

/** Shown as a picture the browser draws itself: scripts in it cannot run in an `img`. */
export const isPicture = (kind: ArtifactKind): boolean => kind === "svg" || kind === "image";

/**
 * What the list of a task's artifacts is read again on: which sessions the task has and the
 * status of each. Not its events: reading the list walks the disk and runs git, so it must not
 * run on every event of a running agent. The tool's Refresh button reads it on demand.
 */
export const artifactsVersion = (sessions: readonly Session[], task: string): string =>
  sessions
    .filter((session) => session.root_session_id === task)
    .map((session) => `${session.id}:${session.status}`)
    .join("|");
