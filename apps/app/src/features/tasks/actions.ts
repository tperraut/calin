// Archive, unarchive and pin, with the line that says why one failed. The left panel, the archived
// page and the Ship tool share it. Archiving needs the paired browser (the server's guard says so
// in its answer, which the line quotes); pinning does not. Archiving a task whose work is all
// merged first offers to clean it up (workspace spec, section 2, "Cleaning up merged work").
import type { CleanupItem } from "@calin/client/gen/CleanupItem";
import type { CleanupPlan } from "@calin/client/gen/CleanupPlan";
import type { CleanupResult } from "@calin/client/gen/CleanupResult";
import type { Session } from "@calin/client/gen/Session";
import { createSignal, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { offersCleanup, requestFor } from "../cleanup/model";

/** A task being archived whose clean-up the dialog offers. */
export type PendingArchive = { session: Session; plan: CleanupPlan };

export function useTaskActions() {
  const { api, sessions } = useContext(AppDataContext);
  const [problem, setProblem] = createSignal<string | undefined>();
  const [pending, setPending] = createSignal<PendingArchive | undefined>();
  const attempt = (session: Session, doing: string, action: Promise<void>) => {
    setProblem(undefined);
    action.catch((error: unknown) => {
      setProblem(`Could not ${doing} “${session.title}”: ${messageOf(error)}`);
    });
  };
  const archiveNow = (session: Session) =>
    attempt(session, "archive", sessions.setArchived(session.id, true));
  return {
    /** Why the last action failed, until the next one. */
    problem,
    /** The archive waiting on the clean-up dialog's answer. */
    pending,
    /**
     * Archives the task, or first offers to clean it up when every repo of its tree is merged or
     * empty. A plan that cannot be read never holds the archive up: it archives as before.
     */
    archive: (session: Session) => {
      setProblem(undefined);
      api.cleanupPlan(session.id).then(
        (plan) => (offersCleanup(plan) ? setPending({ session, plan }) : archiveNow(session)),
        () => archiveNow(session),
      );
    },
    /** The dialog's "Archive and clean up": archived first, as the server requires. */
    archiveAndClean: async (
      session: Session,
      items: readonly CleanupItem[],
      discardUnsaved: boolean,
    ): Promise<CleanupResult> => {
      await sessions.setArchived(session.id, true);
      if (items.length === 0) return { items: [] };
      const scope = { scope: "task" as const, session_id: session.id };
      return api.cleanUp(requestFor(scope, items, discardUnsaved));
    },
    /** The dialog's "Archive only". */
    archiveOnly: (session: Session) => sessions.setArchived(session.id, true),
    closeArchive: () => setPending(undefined),
    unarchive: (session: Session) =>
      attempt(session, "unarchive", sessions.setArchived(session.id, false)),
    pin: (session: Session, pinned: boolean) =>
      attempt(session, pinned ? "pin" : "unpin", sessions.setPinned(session.id, pinned)),
  };
}

export type TaskActions = ReturnType<typeof useTaskActions>;
