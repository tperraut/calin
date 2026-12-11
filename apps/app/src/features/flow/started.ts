// A task the New task page just started: its Flow opens on the chat of its lead as soon as that
// agent exists (the server starts it after the answer to the start, once the repos are ready).
import { createSignal } from "solid-js";

/** How long after the start the Flow still moves to the lead's chat by itself. */
export const STARTED_MS = 60_000;

const [started, setStarted] = createSignal<{ task: string; at: number } | undefined>();

export const markStarted = (task: string): void => void setStarted({ task, at: Date.now() });

export const clearStarted = (): void => void setStarted(undefined);

/** Whether `task` was started from this page a moment ago and has not opened its lead's chat yet. */
export const justStarted = (task: string): boolean => {
  const one = started();
  return one !== undefined && one.task === task && Date.now() - one.at < STARTED_MS;
};
