import { href, taskHref, type Address, type Tool } from "./address";

/** What a key press asks for: an address to open, or a panel to show or hide. */
export type KeyAction = { go: string } | { toggle: "left" | "right" };

const TOOL_KEYS: Readonly<Record<string, Tool>> = {
  KeyC: "changes",
  KeyS: "ship",
  KeyT: "terminal",
};

/**
 * The app's keys (the tooltips name them). A key is matched by its physical place (`code`), so
 * it works on every keyboard layout and with Option on a Mac.
 */
export function keyAction(
  event: Pick<KeyboardEvent, "code" | "altKey" | "ctrlKey" | "metaKey" | "shiftKey">,
  address: Address,
): KeyAction | undefined {
  if (event.shiftKey) return undefined;
  if ((event.ctrlKey || event.metaKey) && !event.altKey && event.code === "KeyK") {
    return { go: href({ view: "search" }) };
  }
  if (!event.altKey || event.ctrlKey || event.metaKey) return undefined;
  if (event.code === "KeyN") return { go: href({ view: "new" }) };
  if (event.code === "KeyE") return { toggle: "left" };
  if (event.code === "KeyA") return { toggle: "right" };
  const tool = TOOL_KEYS[event.code];
  if (tool !== undefined && address.view === "task")
    return { go: taskHref(address.task, tool, address) };
  return undefined;
}
