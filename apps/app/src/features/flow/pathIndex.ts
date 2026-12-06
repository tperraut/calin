import type { SessionView } from "@calin/client/sessionView";
import { createContext, type Accessor } from "solid-js";
import { absolutePath, type PathIndex } from "../../model/externalEditor";

/** The paths a conversation may link; absent where no session is known (no link then). */
export const PathIndexContext = createContext<Accessor<PathIndex> | null>(null);

/** A session's worktrees and the files its agents read or wrote (tool calls, file changes). */
export function pathIndexOf(
  view: Pick<SessionView, "repos" | "transcript" | "changedFiles">,
): PathIndex {
  const files = new Set<string>();
  const add = (path: string, root?: string) => {
    const abs = absolutePath({ path, root });
    if (abs !== undefined) files.add(abs);
  };
  for (const entry of view.transcript) {
    if (entry.kind === "item" && entry.item.content.kind === "tool") {
      for (const location of entry.item.content.locations) add(location);
    }
  }
  for (const change of view.changedFiles) {
    add(change.path, view.repos.find((repo) => repo.id === change.sessionRepoId)?.path);
  }
  return { roots: view.repos.map((repo) => repo.path), files };
}
