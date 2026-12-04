// Pinning a task, kept on the client side until the server stores it. The server does not
// expose a pin yet (the team-model lot adds it as an optional field): until then nothing is
// pinned and pinning does nothing. Switch both functions to the new field here, and only here.
import type { Session } from "@calin/client/gen/Session";

/** Whether the task stays at the top of the list, in the Pinned group. */
export function isPinned(_session: Session): boolean {
  return false;
}

/** Whether pinning works yet: the pin button says so in its tooltip until it does. */
export const PINNING_AVAILABLE = false;

/** Pins or unpins a task. A no-op until the server stores pins. */
export function setPinned(_session: Session, _pinned: boolean): Promise<void> {
  return Promise.resolve();
}
