// The writes on pull requests that the pull request preview makes: mark drafts ready, and
// merge in order. Every write goes through an existing route; the server's own
// guards (a paired browser, a confirmation bound to what is done) stay in force.
import type { Api } from "@calin/client/api/http";
import type { MergeMethod } from "@calin/client/gen/MergeMethod";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import { COPILOT_REVIEWER } from "@calin/client/work";
import { createSignal } from "solid-js";
import { messageOf } from "../../app/errors";
import { copilotBlock, mergeOrder, type PullEntry } from "./merge";
import type { WorkStore } from "./work";

export type PullActionsApi = Pick<
  Api,
  "markReady" | "requestReview" | "confirm" | "mergePullRequest"
>;

const keyOf = (pull: Pick<WorkPullRequest, "repo_id" | "number">): string =>
  `${pull.repo_id}#${pull.number}`;

/** Where one pull request of a merge stands. */
export type MergeProgress = "waiting" | "running" | "merged" | { failed: string };

/**
 * `repoName` names a pull request's repo in an error; `after` runs when an action ends, whether it
 * went through or not, so the screen reads the pull requests again.
 */
export function createPullActions(
  api: PullActionsApi,
  repoName: (pull: WorkPullRequest) => string,
  after: () => Promise<unknown>,
) {
  // What the last action said went wrong, under the control that ran it.
  const [problem, setProblem] = createSignal<string | undefined>();
  const [busy, setBusy] = createSignal(false);
  const [progress, setProgress] = createSignal<ReadonlyMap<string, MergeProgress>>(new Map());

  /**
   * Runs one action: one line says why when it fails, and `after` runs. Resolves to whether it
   * went through.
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
      await after();
    }
    return ok;
  }

  const named = (pull: WorkPullRequest, failure: unknown): Error =>
    new Error(`${repoName(pull)} #${pull.number}: ${messageOf(failure)}`);

  return {
    problem,
    busy,
    progress,
    repoName,
    act,
    named,
    /** Forgets what the last actions said and did. */
    reset(): void {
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
    /**
     * Asks Copilot to review the pull request (a confirmed action, like marking ready), read
     * again first: one that is finished, or cannot be read, is not asked for.
     */
    askCopilot: (pull: WorkPullRequest, work: Pick<WorkStore, "readPull" | "startCopilotWait">) =>
      act(async () => {
        const fresh = await work.readPull(pull.repo_id, pull.number).catch((failure: unknown) => {
          throw named(pull, failure);
        });
        const why = copilotBlock({ pull: fresh.pull_request }, repoName);
        if (why !== undefined) throw new Error(why.text);
        await api
          .requestReview(pull.repo_id, pull.number, COPILOT_REVIEWER)
          .catch((failure: unknown) => {
            throw named(pull, failure);
          });
        work.startCopilotWait(pull);
      }),
    /**
     * Merges the pull requests in order, each bound to the head commit the dialog showed and to
     * its own confirmation. The first that fails stops the rest: nothing later is merged.
     */
    merge: (method: MergeMethod, shown: readonly PullEntry[]) =>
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
    clearProgress: () => setProgress(new Map()),
  };
}

export type PullActions = ReturnType<typeof createPullActions>;
