import { createSignal, onSettled, type Accessor } from "solid-js";

/**
 * The clock of a component that counts time (an elapsed time, a countdown): the time now, which
 * moves every `tickMs`, and a way to read the clock at once.
 */
export function useNow(tickMs: number): [now: Accessor<number>, refresh: () => void] {
  const [now, setNow] = createSignal(Date.now());
  onSettled(() => {
    const timer = setInterval(() => setNow(Date.now()), tickMs);
    return () => clearInterval(timer);
  });
  return [now, () => setNow(Date.now())];
}
