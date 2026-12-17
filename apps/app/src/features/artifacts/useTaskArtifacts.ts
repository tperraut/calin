import type { Api } from "@calin/client/api/http";
import type { Artifact } from "@calin/client/gen/Artifact";
import { createEffect, createMemo, createSignal, useContext, type Accessor } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { artifactKey, artifactsVersion } from "./model";

export type TaskArtifacts = {
  /** Undefined until the first answer. */
  list: Accessor<readonly Artifact[] | undefined>;
  byKey: (key: string | undefined) => Artifact | undefined;
  /** Why the last read failed, until one works. */
  problem: Accessor<string | undefined>;
  /** Reads the list again now. */
  refresh: () => void;
};

/**
 * What the task and the sessions it dispatched produced (`GET /sessions/{id}/artifacts`), read
 * again whenever `version` moves and whenever `refresh` is called.
 */
export function createTaskArtifacts(
  api: Pick<Api, "listArtifacts">,
  task: Accessor<string>,
  version: Accessor<unknown>,
): TaskArtifacts {
  const [list, setList] = createSignal<readonly Artifact[] | undefined>();
  const [problem, setProblem] = createSignal<string | undefined>();
  const [reads, setReads] = createSignal(0);
  createEffect(task, () => {
    setList(undefined);
    setProblem(undefined);
  });
  createEffect(
    () => [task(), version(), reads()] as const,
    ([id]) => {
      let current = true;
      api.listArtifacts(id).then(
        (artifacts) => {
          if (!current) return;
          setList(artifacts);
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
  return {
    list,
    byKey: (key) => list()?.find((one) => artifactKey(one) === key),
    problem,
    refresh: () => setReads((count) => count + 1),
  };
}

/** The task's artifacts, read again when a session of the task starts or changes status. */
export function useTaskArtifacts(task: Accessor<string>): TaskArtifacts {
  const { api, sessions } = useContext(AppDataContext);
  // A memo: the string stays the same while events move on, so nothing reads again.
  const version = createMemo(() => artifactsVersion(sessions.list(), task()));
  return createTaskArtifacts(api, task, version);
}
