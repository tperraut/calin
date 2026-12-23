// What the Artifacts tool and the Info panel say about an artifact. Pure.
import type { Artifact } from "@calin/client/gen/Artifact";
import type { ArtifactKind } from "@calin/client/gen/ArtifactKind";
import type { Session } from "@calin/client/gen/Session";
import type { SessionView } from "@calin/client/sessionView";
import { compare } from "../../ui/sort";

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

export const ARTIFACT_ORDERS = ["newest", "name", "value"] as const;
export type ArtifactOrder = (typeof ARTIFACT_ORDERS)[number];

export function plannerRecap(view: SessionView): string {
  if (!["review", "shipping", "done"].includes(view.status ?? "")) return "";
  const lead = view.agents.findLast((agent) => agent.role === "lead");
  if (!lead) return "";
  for (let i = view.transcript.length - 1; i >= 0; i--) {
    const entry = view.transcript[i];
    if (entry.kind !== "item" || entry.agentId !== lead.id) continue;
    const { content, status } = entry.item;
    if (content.kind === "text" && status === "completed") return content.text;
  }
  return "";
}

function artifactPaths(list: readonly Artifact[]) {
  const byPath = new Map<string, Artifact | undefined>();
  for (const one of list) {
    for (const path of new Set([artifactWhere(one), one.path, artifactName(one)])) {
      byPath.set(path, byPath.has(path) ? undefined : one);
    }
  }
  return byPath;
}

function referencedArtifacts(list: readonly Artifact[], recap: string) {
  const byPath = artifactPaths(list);
  const referenced = new Set<Artifact>();
  for (const [word, token = word] of recap.matchAll(/`([^`\n]+)`|[\p{L}\p{N}_@+~./%-]+/gu)) {
    let path = token.replace(/^\.\/|\.+$/g, "").replaceAll("%20", " ");
    if (path.startsWith("/")) {
      while (path.includes("/") && !byPath.has(path)) path = path.slice(path.indexOf("/") + 1);
    }
    const file = byPath.get(path);
    if (file) referenced.add(file);
  }
  return referenced;
}

export function artifactCards(
  list: readonly Artifact[],
  query: string,
  order: ArtifactOrder,
  recap = "",
) {
  const search = query.trim().toLowerCase();
  const matches = list.filter((one) =>
    [artifactWhere(one), one.session_title, KIND_LABEL[one.kind], one.kind].some((field) =>
      field.toLowerCase().includes(search),
    ),
  );
  if (order === "name") matches.sort((a, b) => compare(artifactName(a), artifactName(b)));
  if (order === "value" && recap) {
    const referenced = referencedArtifacts(list, recap);
    matches.sort((a, b) => Number(referenced.has(b)) - Number(referenced.has(a)));
  }
  return matches;
}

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
