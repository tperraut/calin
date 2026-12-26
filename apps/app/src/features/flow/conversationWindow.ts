import { createMemo, createSignal, untrack, type Accessor } from "solid-js";
import type { Block } from "./conversation";

const PAGE = 30;
const pageStart = (end: number) => Math.max(0, end - PAGE);

export function readingPlace(value: string | undefined) {
  if (!value) return;
  const split = value.indexOf(":");
  const top = Number(split < 0 ? value : value.slice(0, split));
  if (!Number.isFinite(top) || top < 0) return;
  return { top, first: split < 0 ? undefined : value.slice(split + 1) };
}

export function createConversationWindow(
  blocks: Accessor<readonly Block[]>,
  slot: Accessor<{ saved: ReturnType<typeof readingPlace> }>,
) {
  const ready = createMemo(() => blocks().length > 0);
  const [first, setFirst] = createSignal(() => {
    const { saved } = slot();
    if (!ready()) return undefined;
    const all = untrack(blocks);
    if (saved) return saved.first ?? all[0].key;
    return all[pageStart(all.length)].key;
  });
  const indexOf = (key: string | undefined) => blocks().findLastIndex((block) => block.key === key);
  const start = createMemo(() => {
    const index = indexOf(first());
    return index < 0 ? pageStart(blocks().length) : index;
  });
  const shown = createMemo(() => (start() === 0 ? blocks() : blocks().slice(start())));
  return {
    shown,
    place(top: number) {
      const block = shown()[0];
      if (block) return `${Math.max(0, Math.round(top))}:${block.key}`;
    },
    hasOlder: () => start() > 0,
    showOlder: () => setFirst(blocks()[pageStart(start())].key),
    reveal(key: string) {
      const index = indexOf(key);
      if (index >= 0 && index < start()) setFirst(key);
    },
  };
}
