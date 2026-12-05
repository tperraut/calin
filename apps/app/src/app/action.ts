import { createSignal } from "solid-js";
import { messageOf } from "./errors";

/** Runs one action at a time and keeps what went wrong for the line under the buttons. */
export function createAction() {
  const [busy, setBusy] = createSignal(false);
  const [problem, setProblem] = createSignal<string | undefined>();
  const run = (work: () => Promise<void>) => {
    if (busy()) return;
    setBusy(true);
    setProblem(undefined);
    work().then(
      () => setBusy(false),
      (error: unknown) => {
        setProblem(messageOf(error));
        setBusy(false);
      },
    );
  };
  return { busy, problem, run };
}
