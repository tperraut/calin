import { describe, expect, test } from "vite-plus/test";
import { arrowStep, movedPair, pairLabel, samePair, withPair } from "./fallback";

const codex = { runner: "codex", model: "gpt-6" };
const claude = { runner: "claude", model: null };
const mock = { runner: "mock", model: "mock-2" };

describe("fallback order", () => {
  test("a pair is added once", () => {
    expect(withPair([codex], claude)).toEqual([codex, claude]);
    const order = [codex];
    expect(withPair(order, { runner: "codex", model: "gpt-6" })).toBe(order);
    expect(withPair(order, { runner: "codex", model: null })).toHaveLength(2);
    expect(samePair(claude, { runner: "claude", model: undefined as unknown as null })).toBe(true);
  });

  test("a pair moves within the ends of the list", () => {
    const order = [codex, claude, mock];
    expect(movedPair(order, 2, -1)).toEqual([codex, mock, claude]);
    expect(movedPair(order, 0, 1)).toEqual([claude, codex, mock]);
    expect(movedPair(order, 0, -1)).toBe(order);
    expect(movedPair(order, 2, 1)).toBe(order);
    expect(movedPair(order, 5, -1)).toBe(order);
  });

  test("a pair reads as runner and model", () => {
    expect(pairLabel(codex)).toBe("codex · gpt-6");
    expect(pairLabel(claude)).toBe("claude · default");
  });

  test("Alt and an arrow move a row one place", () => {
    expect(arrowStep({ altKey: true, key: "ArrowUp" })).toBe(-1);
    expect(arrowStep({ altKey: true, key: "ArrowDown" })).toBe(1);
    expect(arrowStep({ altKey: false, key: "ArrowUp" })).toBeUndefined();
    expect(arrowStep({ altKey: true, key: "Enter" })).toBeUndefined();
  });
});
