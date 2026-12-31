// Archive, unarchive and pin, with the line that says why one failed. The left panel, the archived
// page share it. Archiving needs the paired browser (the server's guard says so
// in its answer, which the line quotes); pinning does not. Archiving a task whose work is all
// merged, or that has containers, first offers to clean it up (workspace spec, section 2, "Cleaning
// up merged work").
import type { CleanupPlan } from "@calin/client/gen/CleanupPlan";
import type { CleanupResult } from "@calin/client/gen/CleanupResult";
import type { Session } from "@calin/client/gen/Session";
import { createSignal, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import {
  archiveNotice,
  archiveOffer,
  type CleanupChoice,
  isEmpty,
  requestFor,
} from "../cleanup/model";

/** A task being archived whose clean-up the dialog offers. */
export type PendingArchive = { session: Session; plan: CleanupPlan };

export function useTaskActions() {
  const { api, sessions, toasts } = useContext(AppDataContext);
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
     * empty, or when it has containers. A plan that cannot be read never holds the archive up: it archives as before.
     */
    archive: (session: Session) => {
      setProblem(undefined);
      api.cleanupPlan(session.id).then(
        (read) => {
          const plan = archiveOffer(read);
          if (plan) setPending({ session, plan });
          else archiveNow(session);
        },
        () => archiveNow(session),
      );
    },
    /**
     * The dialog's "Archive and clean up": archived first, as the server requires. The work goes
     * on after the dialog closed, and a notice says what it came to.
     */
    archiveAndClean: (session: Session, choice: CleanupChoice): void => {
      const work = async (): Promise<CleanupResult> => {
        await sessions.setArchived(session.id, true);
        if (isEmpty(choice)) return { items: [] };
        const scope = { scope: "task" as const, session_id: session.id };
        return api.cleanUp(requestFor(scope, choice));
      };
      work().then(
        (result) => toasts.show(archiveNotice(session.title, choice, result)),
        (error: unknown) =>
          toasts.show({
            tone: "error",
            text: `Could not archive and clean up “${session.title}”: ${messageOf(error)}`,
            lines: [],
          }),
      );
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
