// Archive, unarchive and pin, with the line that says why one failed. The left panel and the
// archived page share it. Archiving needs the paired browser (the server's guard says so in its
// answer, which the line quotes); pinning does not.
import type { Session } from "@calin/client/gen/Session";
import { createSignal, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";

export function useTaskActions() {
  const { sessions } = useContext(AppDataContext);
  const [problem, setProblem] = createSignal<string | undefined>();
  const attempt = (session: Session, doing: string, action: Promise<void>) => {
    setProblem(undefined);
    action.catch((error: unknown) => {
      setProblem(`Could not ${doing} “${session.title}”: ${messageOf(error)}`);
    });
  };
  return {
    /** Why the last action failed, until the next one. */
    problem,
    archive: (session: Session) =>
      attempt(session, "archive", sessions.setArchived(session.id, true)),
    unarchive: (session: Session) =>
      attempt(session, "unarchive", sessions.setArchived(session.id, false)),
    pin: (session: Session, pinned: boolean) =>
      attempt(session, pinned ? "pin" : "unpin", sessions.setPinned(session.id, pinned)),
  };
}
