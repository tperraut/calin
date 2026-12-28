import { onCleanup } from "solid-js";

/** `run`, doing nothing once the component that calls this is gone. */
export function whileShown(run: () => void): () => void {
  let shown = true;
  onCleanup(() => {
    shown = false;
  });
  return () => {
    if (shown) run();
  };
}
