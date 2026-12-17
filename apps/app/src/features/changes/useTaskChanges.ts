import type { RepoChanges } from "@calin/client/gen/RepoChanges";
import { readStored, writeStored } from "@calin/client/storage";
import { createContext, createEffect, createMemo, createSignal, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { sessionVersion } from "../../app/sessionDetail";
import { useAddress } from "../../app/useAddress";

type Targets = Readonly<Record<string, string>>;
export type Comparison = RepoChanges & { choice?: string; pending: boolean };
type Answer = { id: string; repos: RepoChanges[]; targets: Targets; version: string };

export function unavailable(repo: Comparison): boolean {
  return (
    !repo.pending && !repo.branch_deleted && repo.choice !== undefined && repo.base_ref === null
  );
}

function storedTargets(key: string): Targets {
  const saved = readStored(key);
  if (!saved || typeof saved !== "object" || Array.isArray(saved)) return {};
  return Object.fromEntries(
    Object.entries(saved).filter(
      (entry): entry is [string, string] => typeof entry[1] === "string" && entry[1] !== "",
    ),
  );
}

export function createTaskChanges() {
  const { api, sessions } = useContext(AppDataContext);
  const address = useAddress();
  const task = createMemo(() => {
    const here = address();
    return here.view === "task" &&
      (here.panel === "changes" || here.tool === "changes" || here.tool === "editor")
      ? here.task
      : undefined;
  });
  const key = () => `calin.app.comparisons.v1.${task()}`;
  const [targets, setTargets] = createSignal<Targets>(() => (task() ? storedTargets(key()) : {}));
  const [answer, setAnswer] = createSignal<Answer>();
  const [problem, setProblem] = createSignal<string>();
  createEffect(targets, () => {
    setProblem(undefined);
  });
  createEffect(
    () => {
      const id = task();
      return id && { id, selected: targets(), version: sessionVersion(sessions.get(id)) };
    },
    (request) => {
      if (!request) {
        setAnswer(undefined);
        return;
      }
      const { id, selected, version } = request;
      let current = true;
      api.getChanges(id, Object.keys(selected).length > 0 ? selected : undefined).then(
        (repos) => {
          if (!current) return;
          setAnswer({ id, repos, targets: selected, version });
          setProblem(undefined);
        },
        (error: unknown) => {
          if (current) setProblem(messageOf(error));
        },
      );
      return () => {
        current = false;
      };
    },
  );
  const list = createMemo(() => {
    const read = answer();
    if (!read || read.id !== task()) return;
    return read.repos.map((repo): Comparison => {
      const choice = targets()[repo.session_repo_id];
      const pending = read.targets[repo.session_repo_id] !== choice;
      return pending
        ? { ...repo, choice, pending, files: [], added: 0, removed: 0, target: undefined }
        : { ...repo, choice, pending };
    });
  });
  function choose(repo: string, branch: string) {
    const next = { ...targets() };
    if (branch) next[repo] = branch;
    else delete next[repo];
    writeStored(key(), next);
    setTargets(next);
  }
  const version = createMemo(() => answer()?.version);
  return { list, problem, choose, version };
}

export const TaskChangesContext = createContext<ReturnType<typeof createTaskChanges>>();
