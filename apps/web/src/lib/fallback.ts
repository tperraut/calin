import type { RunnerModel } from "@calin/client/gen/RunnerModel";

/** Two pairs name the same runner and model. */
export const samePair = (a: RunnerModel, b: RunnerModel): boolean =>
  a.runner === b.runner && (a.model ?? null) === (b.model ?? null);

/** `order` with `pair` added at the end; unchanged when it is there already. */
export function withPair(order: readonly RunnerModel[], pair: RunnerModel): readonly RunnerModel[] {
  return order.some((held) => samePair(held, pair)) ? order : [...order, pair];
}

/** `order` with the pair at `index` moved `by` places, held to the ends of the list. */
export function movedPair(
  order: readonly RunnerModel[],
  index: number,
  by: number,
): readonly RunnerModel[] {
  const to = Math.min(Math.max(index + by, 0), order.length - 1);
  if (index < 0 || index >= order.length || to === index) return order;
  const next = [...order];
  const [pair] = next.splice(index, 1);
  next.splice(to, 0, pair);
  return next;
}

/** "codex · gpt-6", or "codex · default" for the runner's own choice. */
export const pairLabel = (pair: RunnerModel): string =>
  `${pair.runner} · ${pair.model ?? "default"}`;

/** Alt+Up is -1, Alt+Down is +1: how far a key moves a row; `undefined` for any other key. */
export function arrowStep(event: Pick<KeyboardEvent, "altKey" | "key">): number | undefined {
  if (!event.altKey) return undefined;
  return { ArrowUp: -1, ArrowDown: 1 }[event.key];
}
