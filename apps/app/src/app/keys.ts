import { href, taskHref, type Address, type Tool } from "./address";

/** What a key press asks for: an address to open, or a panel to show or hide. */
export type KeyAction = { go: string } | { toggle: "left" | "right" };

export type ShortcutId = "search" | "new" | "home" | "left" | "right" | Tool;

/**
 * One shortcut. The table below is the only place the keys are written: the key handler reads
 * it, and the Shortcuts page and the tooltips' wording come from it. A key is matched by its
 * physical place (`code`), so it works on every keyboard layout and with Option on a Mac.
 */
export type Shortcut = {
  id: ShortcutId;
  /** What it does, as the Shortcuts page says it. */
  action: string;
  /** The physical key. */
  code: string;
  /** Needs Ctrl (⌘ on a Mac). Alt is the other modifier. A shortcut with neither is a plain key. */
  ctrl?: boolean;
  alt?: boolean;
  /** Where it goes from `address`; `undefined` when it does nothing there. */
  run: (address: Address) => KeyAction | undefined;
  /** Where it works, for the Shortcuts page. */
  where?: string;
};

const toolKey = (code: string, tool: Tool, action: string): Shortcut => ({
  id: tool,
  action,
  code,
  alt: true,
  where: "In a task",
  run: (address) =>
    address.view === "task" ? { go: taskHref(address.task, tool, address) } : undefined,
});

export const SHORTCUTS: readonly Shortcut[] = [
  {
    id: "search",
    action: "Search",
    code: "KeyK",
    ctrl: true,
    run: () => ({ go: href({ view: "search" }) }),
  },
  {
    id: "new",
    action: "New task",
    code: "KeyN",
    alt: true,
    run: () => ({ go: href({ view: "new" }) }),
  },
  {
    id: "home",
    action: "Home terminal",
    code: "KeyH",
    alt: true,
    run: () => ({ go: href({ view: "terminal" }) }),
  },
  {
    id: "left",
    action: "Show or hide the left panel",
    code: "KeyE",
    alt: true,
    run: () => ({ toggle: "left" }),
  },
  {
    id: "right",
    action: "Show or hide the right panel",
    code: "KeyA",
    alt: true,
    run: () => ({ toggle: "right" }),
  },
  toolKey("KeyC", "changes", "Changes"),
  toolKey("KeyS", "ship", "Ship"),
  toolKey("KeyT", "terminal", "Terminal"),
];

/** The letter of a physical key: `KeyK` is "K". */
const letterOf = (code: string): string => code.replace(/^Key/, "");

/**
 * This browser runs on an Apple system, where ⌘ does what Ctrl does elsewhere and Option sits
 * where Alt is. An iPad says it is a Mac, which is right for a keyboard.
 */
export const APPLE = /Mac|iPhone|iPad/.test(globalThis.navigator?.platform ?? "");

/** The names of the two modifiers, as this platform's keyboards print them. */
const modifiers = (apple: boolean) =>
  apple ? { ctrl: "⌘", alt: "⌥" } : { ctrl: "CTRL", alt: "ALT" };

/** A shortcut as the tooltips write it: "CTRL K", "ALT N"; on a Mac "⌘ K", "⌥ N". */
export const keysOf = (shortcut: Shortcut, apple = APPLE): string => {
  const names = modifiers(apple);
  return `${shortcut.ctrl === true ? `${names.ctrl} ` : ""}${shortcut.alt === true ? `${names.alt} ` : ""}${letterOf(shortcut.code)}`;
};

/** The keys of one shortcut, as a tooltip writes them. */
export const keysFor = (id: ShortcutId): string =>
  keysOf(SHORTCUTS.find((one) => one.id === id) as Shortcut);

/** The target of a key press is a field the user types in. */
export function isTyping(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  return target.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName);
}

/**
 * What a key press asks for at `address`. A shortcut that is a plain key (no Ctrl, no Alt) never
 * fires while the user types in a field; one with a modifier always does.
 */
export function keyAction(
  event: Pick<KeyboardEvent, "code" | "altKey" | "ctrlKey" | "metaKey" | "shiftKey"> &
    Partial<Pick<KeyboardEvent, "target">>,
  address: Address,
): KeyAction | undefined {
  if (event.shiftKey) return undefined;
  const ctrl = event.ctrlKey || event.metaKey;
  const typing = isTyping(event.target ?? null);
  const shortcut = SHORTCUTS.find(
    (one) =>
      one.code === event.code &&
      (one.ctrl === true) === ctrl &&
      (one.alt === true) === event.altKey &&
      !(typing && one.ctrl !== true && one.alt !== true),
  );
  return shortcut?.run(address);
}

/** Sends a message or starts a task from a text box; not in the table because it is not a shortcut of the app's own. */
export const sendKeys = (apple = APPLE): string => `${modifiers(apple).ctrl} ENTER`;
export const SEND_KEYS = sendKeys();
