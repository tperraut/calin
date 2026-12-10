// Whether the conversation's message box is on screen: the box reports it, the task header reads
// it, so Stop task shows in exactly one of the two places and the condition is computed once.
import { createContext } from "solid-js";

/** Called by the conversation with whether its message box is shown; absent outside a task page. */
export const BoxShownContext = createContext<(shown: boolean) => void>();
