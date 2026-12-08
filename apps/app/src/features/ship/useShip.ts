// What the Ship tool reads from the server and the writes it makes: the task's pull requests, each
// in full, and the steps that change them. Every write goes through an existing route; the
// server's own guards (a paired browser, a confirmation bound to what is done) stay in force.
import type { Api } from "@calin/client/api/http";
import type { SessionDetail } from "@calin/client/gen/SessionDetail";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import { createSignal, type Accessor } from "solid-js";
import { messageOf } from "../../app/errors";
import type { ShipPull } from "../github/merge";
import { isInFlight, repoKeyOf, shortRepo } from "../github/model";
import { createPullActions } from "../github/pullActions";

export type { MergeProgress } from "../github/pullActions";

export type ShipApi = Pick<
  Api,
  | "sessionPullRequests"
  | "getPullRequest"
  | "getSession"
  | "markReady"
  | "requestReview"
  | "confirm"
  | "mergePullRequest"
  | "removeWorktrees"
>;

/** How often the open tool reads the pull requests again. */
export const SHIP_REFRESH_MS = 15_000;

export function createShip(api: ShipApi, task: Accessor<string>) {
  const [pulls, setPulls] = createSignal<readonly ShipPull[] | undefined>();
  const [detail, setDetail] = createSignal<SessionDetail | undefined>();
  const [error, setError] = createSignal<string | undefined>();
  let generation = 0;

  /** The repo as the task names it, else the end of its `owner/repo`. */
  const repoName = (pull: WorkPullRequest): string =>
    detail()?.repos.find((repo) => repo.repo_id === pull.repo_id)?.name ??
    shortRepo(repoKeyOf(pull));

  /** Reads the task's pull requests; resolves to them, or `undefined` when the read failed. */
  async function load(id: string): Promise<readonly ShipPull[] | undefined> {
    const mine = ++generation;
    try {
      const list = await api.sessionPullRequests(id);
      // Each pull request still to merge is read in full: its head commit and review requests.
      const full = await Promise.all(
        list.map(async (pull): Promise<ShipPull> => {
          if (!isInFlight(pull.state)) return { pull };
          try {
            return { pull, detail: await api.getPullRequest(pull.repo_id, pull.number) };
          } catch {
            return { pull };
          }
        }),
      );
      const session = await api.getSession(id);
      if (mine !== generation) return undefined;
      const shown = full.map((one) => ({
        pull: one.detail?.pull_request ?? one.pull,
        detail: one.detail,
      }));
      setPulls(shown);
      setDetail(session);
      setError(undefined);
      return shown;
    } catch (failure) {
      if (mine === generation) setError(messageOf(failure));
      return undefined;
    }
  }

  // Ready and merge are the writes the pull request preview makes too.
  const actions = createPullActions(api, repoName, () => load(task()));
  const { act, named } = actions;

  return {
    pulls,
    detail,
    error,
    problem: actions.problem,
    busy: actions.busy,
    progress: actions.progress,
    repoName,
    load,
    /** Forgets everything of the task shown: the tool now shows another one. */
    reset(): void {
      generation += 1;
      setPulls(undefined);
      setDetail(undefined);
      setError(undefined);
      actions.reset();
    },
    markReady: actions.markReady,
    merge: actions.merge,
    /** Asks `reviewer` to review each of these pull requests. */
    askReview: (reviewer: string, targets: readonly WorkPullRequest[]) =>
      act(async () => {
        for (const pull of targets) {
          await api.requestReview(pull.repo_id, pull.number, reviewer).catch((failure: unknown) => {
            throw named(pull, failure);
          });
        }
      }),
    /** Deletes the task's worktrees; the ones the server refuses say why. */
    deleteWorktrees: () =>
      act(async () => {
        const worktrees = (detail()?.repos ?? [])
          .filter((repo) => repo.mode === "write")
          .map((repo) => ({ session_id: task(), session_repo_id: repo.id }));
        const result = await api.removeWorktrees({ worktrees });
        if (result.refused.length > 0) {
          throw new Error(result.refused.map((one) => one.reason).join("\n"));
        }
      }),
    clearProgress: actions.clearProgress,
  };
}

export type Ship = ReturnType<typeof createShip>;
