// What the Ship tool reads from the server and the writes it makes: the task's pull requests, each
// in full, and the steps that change them. Every write goes through an existing route; the
// server's own guards (a paired browser, a confirmation bound to what is done) stay in force.
import type { Api } from "@calin/client/api/http";
import type { MergeMethod } from "@calin/client/gen/MergeMethod";
import type { SessionDetail } from "@calin/client/gen/SessionDetail";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import { createSignal, type Accessor } from "solid-js";
import { messageOf } from "../../app/errors";
import { isInFlight, repoKeyOf, shortRepo } from "../github/model";
import { mergeOrder, type ShipPull } from "./model";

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

const keyOf = (pull: Pick<WorkPullRequest, "repo_id" | "number">): string =>
  `${pull.repo_id}#${pull.number}`;

/** Where one pull request of a merge stands. */
export type MergeProgress = "waiting" | "running" | "merged" | { failed: string };

export function createShip(api: ShipApi, task: Accessor<string>) {
  const [pulls, setPulls] = createSignal<readonly ShipPull[] | undefined>();
  const [detail, setDetail] = createSignal<SessionDetail | undefined>();
  const [error, setError] = createSignal<string | undefined>();
  // What the last action said went wrong, under the control that ran it.
  const [problem, setProblem] = createSignal<string | undefined>();
  const [busy, setBusy] = createSignal(false);
  const [progress, setProgress] = createSignal<ReadonlyMap<string, MergeProgress>>(new Map());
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

  /**
   * Runs one action: one line says why when it fails, and the pull requests are read again.
   * Resolves to whether it went through.
   */
  async function act(run: () => Promise<void>): Promise<boolean> {
    setBusy(true);
    setProblem(undefined);
    let ok = true;
    try {
      await run();
    } catch (failure) {
      ok = false;
      setProblem(messageOf(failure));
    } finally {
      setBusy(false);
      await load(task());
    }
    return ok;
  }

  const named = (pull: WorkPullRequest, failure: unknown): Error =>
    new Error(`${repoName(pull)} #${pull.number}: ${messageOf(failure)}`);

  return {
    pulls,
    detail,
    error,
    problem,
    busy,
    progress,
    repoName,
    load,
    /** Forgets everything of the task shown: the tool now shows another one. */
    reset(): void {
      generation += 1;
      setPulls(undefined);
      setDetail(undefined);
      setError(undefined);
      setProblem(undefined);
      setProgress(new Map());
    },
    /** Marks the drafts ready, one after the other; the first that fails stops the rest. */
    markReady: (drafts: readonly WorkPullRequest[]) =>
      act(async () => {
        for (const pull of drafts) {
          await api.markReady(pull.repo_id, pull.number).catch((failure: unknown) => {
            throw named(pull, failure);
          });
        }
      }),
    /** Asks `reviewer` to review each of these pull requests. */
    askReview: (reviewer: string, targets: readonly WorkPullRequest[]) =>
      act(async () => {
        for (const pull of targets) {
          await api.requestReview(pull.repo_id, pull.number, reviewer).catch((failure: unknown) => {
            throw named(pull, failure);
          });
        }
      }),
    /**
     * Merges the pull requests in order, each bound to the head commit the dialog showed and to
     * its own confirmation. The first that fails stops the rest: nothing later is merged.
     */
    merge: (method: MergeMethod, shown: readonly ShipPull[]) =>
      act(async () => {
        const order = mergeOrder(shown);
        setProgress(new Map(order.map((one) => [keyOf(one.pull), "waiting" as const])));
        const mark = (pull: WorkPullRequest, state: MergeProgress) =>
          setProgress((known) => new Map(known).set(keyOf(pull), state));
        for (const one of order) {
          const { pull } = one;
          const head_sha = one.detail?.head_sha;
          if (head_sha === undefined) {
            const failed = "the server did not say which commit would be merged";
            mark(pull, { failed });
            throw named(pull, failed);
          }
          mark(pull, "running");
          try {
            const { token } = await api.confirm({
              action: "merge",
              repo_id: pull.repo_id,
              number: pull.number,
              method,
              head_sha,
            });
            await api.mergePullRequest(
              pull.repo_id,
              pull.number,
              { method, confirm: pull.number, head_sha },
              token,
            );
            mark(pull, "merged");
          } catch (failure) {
            mark(pull, { failed: messageOf(failure) });
            throw named(pull, failure);
          }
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
    clearProgress: () => setProgress(new Map()),
  };
}

export type Ship = ReturnType<typeof createShip>;
