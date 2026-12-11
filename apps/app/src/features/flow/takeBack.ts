import { HttpError, type Api } from "@calin/client/api/http";
import type { WithdrawnMessage } from "@calin/client/gen/WithdrawnMessage";
import { messageOf } from "../../app/errors";

/** What taking queued messages back came to. */
export type TakenBack = {
  /** The messages Calin gave back, in the order asked. */
  back: WithdrawnMessage[];
  /** How many the agent had been handed meanwhile (409): they stay sent. */
  handed: number;
  /** Why the rest could not be taken back, when something else failed. */
  failed?: string;
};

/**
 * Takes the user's queued messages `inputIds` back, one after the other and oldest first, so the
 * box gets them in the order they were sent (the "Messages" semantics in `calin-proto/src/api.rs`).
 */
export async function takeBack(
  api: Pick<Api, "withdrawMessage">,
  sessionId: string,
  inputIds: readonly string[],
): Promise<TakenBack> {
  const taken: TakenBack = { back: [], handed: 0 };
  for (const inputId of inputIds) {
    try {
      taken.back.push(await api.withdrawMessage(sessionId, inputId));
    } catch (error) {
      if (error instanceof HttpError && error.status === 409) taken.handed += 1;
      else return { ...taken, failed: messageOf(error) };
    }
  }
  return taken;
}

/** The box's text with the messages taken back after it, a blank line between each. */
export function joinedDraft(draft: string, back: readonly WithdrawnMessage[]): string {
  return [draft.trim(), ...back.map((message) => message.text)]
    .filter((text) => text !== "")
    .join("\n\n");
}
