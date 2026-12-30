import { afterEach, beforeEach, expect, vi } from "vite-plus/test";
import { unmountAll } from "./render";

// happy-dom answers "AltGraph" with the state of Alt; a browser tells the two keys apart.
class BrowserKeyboardEvent extends KeyboardEvent {
  override getModifierState(key: string): boolean {
    return key !== "AltGraph" && super.getModifierState(key);
  }
}
globalThis.KeyboardEvent = BrowserKeyboardEvent;

// Solid's dev build reports reactivity mistakes (an untracked read, a write in an owned scope)
// through the console. A test that triggers one fails here: no browser run would show it.
let complaints: string[] = [];

beforeEach(() => {
  localStorage.clear();
  complaints = [];
  const record = (...args: unknown[]): void => {
    complaints.push(args.map(String).join(" "));
  };
  vi.spyOn(console, "warn").mockImplementation(record);
  vi.spyOn(console, "error").mockImplementation(record);
});

afterEach(() => {
  unmountAll();
  vi.restoreAllMocks();
  expect(complaints).toEqual([]);
});
