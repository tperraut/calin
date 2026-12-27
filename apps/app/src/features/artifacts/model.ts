// What the Artifacts tool and the Info panel say about an artifact. Pure.
import type { Artifact } from "@calin/client/gen/Artifact";
import type { ArtifactKind } from "@calin/client/gen/ArtifactKind";
import type { Session } from "@calin/client/gen/Session";
import type { SessionView } from "@calin/client/sessionView";
import { decodePath } from "../../app/address";
import type { useSessionRepos } from "../../app/sessionDetail";
import { splitPosition } from "../../model/externalEditor";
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

/** How many files of each group the server lists at most (workspace spec, section 7). */
export const GROUP_LIMIT = 200;

/** The files meant for the user, and the other files the agents left, each in the list's order. */
export const artifactGroups = (list: readonly Artifact[]) => ({
  forUser: list.filter((one) => one.for_user),
  other: list.filter((one) => !one.for_user),
});

export const ARTIFACT_ORDERS = ["newest", "name", "value"] as const;
export type ArtifactOrder = (typeof ARTIFACT_ORDERS)[number];

export const successfulTurn = new Set<SessionView["status"]>(["review", "shipping", "done"]);

export function plannerRecap(view: SessionView): string {
  if (!successfulTurn.has(view.status)) return "";
  const leadId = view.agents.findLast((agent) => agent.role === "lead")?.id;
  for (let i = view.transcript.length - 1; i >= 0; i--) {
    const entry = view.transcript[i];
    if (entry.kind !== "item" || entry.agentId !== leadId) continue;
    const { content, status } = entry.item;
    if (content.kind === "text" && status === "completed" && content.text.trim())
      return content.text;
  }
  return "";
}

type SessionRepos = ReturnType<typeof useSessionRepos>;

export function artifactRoot(one: Artifact, reposOf: SessionRepos) {
  if (one.session_repo_id === null) return undefined;
  return reposOf(one.session_id)?.find((repo) => repo.id === one.session_repo_id)?.path;
}

function artifactPaths(list: readonly Artifact[], reposOf: SessionRepos) {
  const byPath = new Map<string, Artifact | undefined>();
  const byName = new Map<string, Artifact | undefined>();
  for (const one of list) {
    const name = artifactName(one);
    byName.set(name, byName.has(name) ? undefined : one);
    const paths = new Set([artifactWhere(one), one.path]);
    const root = artifactRoot(one, reposOf);
    if (root) {
      const full = `${root}/${one.path}`;
      paths.add(full);
      paths.add(full.replace(/^\/(?:home\/[^/]+|Users\/[^/]+|root)\//, "~/"));
    }
    if (one.session_repo_id === null) paths.add(`/sessions/${one.session_id}/work/${one.path}`);
    for (const path of paths) {
      byPath.set(path, byPath.has(path) ? undefined : one);
    }
  }
  return (path: string) => (byPath.has(path) ? byPath.get(path) : byName.get(path));
}

function referencedArtifacts(list: readonly Artifact[], recap: string, reposOf: SessionRepos) {
  const resolve = artifactPaths(list, reposOf);
  const referenced = new Set<Artifact>();
  const destinations = recap.replace(/\[[^\]\n]*\]\(/g, "(");
  const tokens = /`([^`\n]+)`|\(<([^>\n]+)>\)|[\p{L}\p{N}_@+~./%-]+/gu;
  for (const [word, code, link] of destinations.matchAll(tokens)) {
    const token = (code ?? link ?? word).replace(/([:#]L?\d+)-L?\d+$/, "$1");
    const path = decodePath(splitPosition(token).path.replace(/^\.\/|\.+$/g, ""));
    const file = resolve(path) ?? resolve(path.replace(/^~?\/.*?\/sessions\//, "/sessions/"));
    if (file) referenced.add(file);
  }
  return referenced;
}

export function artifactCards(
  list: readonly Artifact[],
  query: string,
  order: ArtifactOrder,
  recap = "",
  reposOf: SessionRepos = () => undefined,
) {
  const search = query.trim().toLowerCase();
  const matches = list.filter((one) =>
    [artifactWhere(one), one.session_title, KIND_LABEL[one.kind], one.kind].some((field) =>
      field.toLowerCase().includes(search),
    ),
  );
  if (order === "name") matches.sort((a, b) => compare(artifactName(a), artifactName(b)));
  if (order === "value" && recap) {
    const referenced = referencedArtifacts(list, recap, reposOf);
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
