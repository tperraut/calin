import type { Api } from "@calin/client/api/http";
import type { Artifact } from "@calin/client/gen/Artifact";
import { createEffect, createSignal, useContext, type Accessor } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { taskTreeVersion } from "../../app/sessionDetail";

export type TaskArtifacts = {
  /** Undefined until the first answer. */
  list: Accessor<readonly Artifact[] | undefined>;
  /** Why the last read failed, until one works. */
  problem: Accessor<string | undefined>;
};

/**
 * What the task and the sessions it dispatched produced (`GET /sessions/{id}/artifacts`), read
 * again whenever `version` moves.
 */
export function createTaskArtifacts(
  api: Pick<Api, "listArtifacts">,
  task: Accessor<string>,
  version: Accessor<unknown>,
): TaskArtifacts {
  const [list, setList] = createSignal<readonly Artifact[] | undefined>();
  const [problem, setProblem] = createSignal<string | undefined>();
  createEffect(
    () => [task(), version()] as const,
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
  return { list, problem };
}

/** The task's artifacts, read again when a session of the task moves. */
export function useTaskArtifacts(task: Accessor<string>): TaskArtifacts {
  const { api, sessions } = useContext(AppDataContext);
  return createTaskArtifacts(api, task, () => taskTreeVersion(sessions.list(), task()));
}
