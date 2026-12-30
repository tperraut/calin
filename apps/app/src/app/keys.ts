import { isNamedKey, keyLabel } from "../ui/keyNames";
import { href, toolHref, type Address, type Tool } from "./address";

/** What a key press asks for: an address to open, or a panel to show or hide. */
export type KeyAction = { go: string } | { toggle: "left" | "right" };

export type ShortcutId = "search" | "new" | "home" | "left" | "right" | Tool;

/**
 * Keys pressed together. A key is matched by its physical place (`code`), so it works on every
 * keyboard layout and with Option on a Mac.
 */
export type KeyCombo = {
  /** The physical key. */
  code: string;
  /** Needs Ctrl (⌘ on a Mac). */
  ctrl?: boolean;
  alt?: boolean;
  shift?: boolean;
};

/**
 * One shortcut. The table below holds the default keys and is the only place they are written;
 * `shortcutsWith` puts the user's own keys over them, and the key handler, the Shortcuts page
 * and the tooltips all read the result.
 */
export type Shortcut = KeyCombo & {
  id: ShortcutId;
  /** What it does, as the Shortcuts page says it. */
  action: string;
  /** Where it goes from `address`; `undefined` when it does nothing there. */
  run: (address: Address) => KeyAction | undefined;
  /** Where it works, for the Shortcuts page. */
  where?: string;
};

/** The keys the user changed, by shortcut; the others have their default. */
export type ShortcutChanges = Partial<Record<ShortcutId, KeyCombo>>;

const toolKey = (code: string, tool: Tool, action: string): Shortcut => ({
  id: tool,
  action,
  code,
  alt: true,
  where: "In a task",
  run: (address) =>
    address.view === "task" ? { go: toolHref(address.task, tool, address) } : undefined,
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
    code: "KeyJ",
    ctrl: true,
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
  toolKey("KeyT", "terminal", "Terminal"),
];

/**
 * This browser runs on an Apple system, where ⌘ does what Ctrl does elsewhere and Option sits
 * where Alt is. An iPad says it is a Mac, which is right for a keyboard.
 */
export const APPLE = /Mac|iPhone|iPad/.test(globalThis.navigator?.platform ?? "");

/** The names of the modifiers, as this platform's keyboards print them. */
const modifiers = (apple: boolean) =>
  apple ? { ctrl: "⌘", alt: "⌥", shift: "⇧" } : { ctrl: "CTRL", alt: "ALT", shift: "SHIFT" };

/** Keys as the tooltips write them: "CTRL K", "ALT SHIFT 1"; on a Mac "⌘ K", "⌥ ⇧ 1". */
export const keysOf = (combo: KeyCombo, apple = APPLE): string => {
  const names = modifiers(apple);
  return [
    combo.ctrl === true ? names.ctrl : undefined,
    combo.alt === true ? names.alt : undefined,
    combo.shift === true ? names.shift : undefined,
    keyLabel(combo.code),
  ]
    .filter((part) => part !== undefined)
    .join(" ");
};

/** The keys of one shortcut of `shortcuts`, as a tooltip writes them. */
export const keysFor = (id: ShortcutId, shortcuts: readonly Shortcut[]): string =>
  keysOf(shortcuts.find((one) => one.id === id) as Shortcut);

type KeyPress = Pick<KeyboardEvent, "code" | "altKey" | "ctrlKey" | "metaKey" | "shiftKey">;

export const comboOf = (event: KeyPress): KeyCombo => ({
  code: event.code,
  ...((event.ctrlKey || event.metaKey) && { ctrl: true }),
  ...(event.altKey && { alt: true }),
  ...(event.shiftKey && { shift: true }),
});

const MODIFIER_CODE =
  /^(?:(?:Control|Shift|Alt|Meta|OS)(?:Left|Right)|CapsLock|NumLock|ScrollLock|Fn|FnLock|)$/;

/** Only a modifier is down (or a key the browser cannot name): the rest of the keys may follow. */
export const isModifierPress = (event: Pick<KeyboardEvent, "code">): boolean =>
  MODIFIER_CODE.test(event.code);

/**
 * Ctrl+S (⌘S): the key that prints S, as browsers read it, or the S key of a layout that prints no
 * Latin letter. It saves, so no shortcut runs on it.
 */
export const isSavePress = (event: KeyPress & Pick<KeyboardEvent, "key">): boolean =>
  (event.ctrlKey || event.metaKey) &&
  !event.altKey &&
  !event.shiftKey &&
  (event.key.toLowerCase() === "s" || (event.code === "KeyS" && !/^[a-z]$/i.test(event.key)));

/**
 * AltGr is down, so the press types a character: Windows reports it as Ctrl+Alt. On an Apple
 * system Option may be reported the same way, and Option is a shortcut's Alt there.
 */
export const isAltGrPress = (
  event: Partial<Pick<KeyboardEvent, "getModifierState">>,
  apple = APPLE,
): boolean => !apple && event.getModifierState?.("AltGraph") === true;

const sameKeys = (a: KeyCombo, b: KeyCombo): boolean =>
  a.code === b.code &&
  (a.ctrl === true) === (b.ctrl === true) &&
  (a.alt === true) === (b.alt === true) &&
  (a.shift === true) === (b.shift === true);

/** The shortcuts with the user's keys over the default ones, in the table's order. */
export const shortcutsWith = (changes: ShortcutChanges): readonly Shortcut[] =>
  SHORTCUTS.map((shortcut) => {
    const keys = changes[shortcut.id];
    if (keys === undefined) return shortcut;
    const { id, action, run, where } = shortcut;
    return { id, action, run, where, ...keys };
  });

/** Why no shortcut may have these keys; `undefined` when one may. */
function unusable(keys: KeyCombo): string | undefined {
  if (keys.ctrl !== true && keys.alt !== true) {
    const names = modifiers(APPLE);
    return `Add ${names.ctrl} or ${names.alt}: a key without one is for typing.`;
  }
  if (sameKeys(keys, { code: "KeyS", ctrl: true })) return SAVE_REFUSAL;
  // The message box sends with Shift or Alt held too.
  if (keys.ctrl === true && ["Enter", "NumpadEnter"].includes(keys.code))
    return `${SEND_KEYS} sends a message.`;
  if (!isNamedKey(keys.code)) return "This key cannot be part of a shortcut.";
  return undefined;
}

/** Why shortcut `id` cannot have these keys while the others are as in `shortcuts`. */
export function refusalOf(
  id: ShortcutId,
  keys: KeyCombo,
  shortcuts: readonly Shortcut[],
): string | undefined {
  const other = shortcuts.find((one) => one.id !== id && sameKeys(one, keys));
  return (
    unusable(keys) ??
    (other === undefined ? undefined : `${keysOf(keys)} is already used by ${other.action}.`)
  );
}

const isFlag = (value: unknown): value is boolean | undefined =>
  value === undefined || typeof value === "boolean";

function readKeys(stored: unknown): KeyCombo | undefined {
  if (typeof stored !== "object" || stored === null) return undefined;
  const { code, ctrl, alt, shift } = stored as Partial<Record<keyof KeyCombo, unknown>>;
  if (typeof code !== "string" || !isFlag(ctrl) || !isFlag(alt) || !isFlag(shift)) return undefined;
  return comboOf({
    code,
    ctrlKey: ctrl === true,
    metaKey: false,
    altKey: alt === true,
    shiftKey: shift === true,
  });
}

/**
 * The changed keys in what a browser stored or a file holds. A change that is broken, is the
 * default, or takes the keys of another shortcut is left out, so no two shortcuts share keys.
 */
export function readChanges(stored: unknown): ShortcutChanges {
  if (typeof stored !== "object" || stored === null) return {};
  const from = stored as Partial<Record<ShortcutId, unknown>>;
  const changes: ShortcutChanges = {};
  for (const shortcut of SHORTCUTS) {
    const keys = readKeys(from[shortcut.id]);
    if (keys !== undefined && !sameKeys(keys, shortcut) && unusable(keys) === undefined)
      changes[shortcut.id] = keys;
  }
  // Leaving a change out gives its shortcut the default keys back, which another change may
  // have taken: look again until none clashes. The default keys do not clash.
  for (;;) {
    const now = shortcutsWith(changes);
    const clashing = now.findLast(
      (one) => changes[one.id] !== undefined && refusalOf(one.id, one, now) !== undefined,
    );
    if (clashing === undefined) return changes;
    delete changes[clashing.id];
  }
}

/** The target of a key press is a field the user types in. */
export function isTyping(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  return target.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName);
}

/**
 * What a key press asks for at `address`. A shortcut that is a plain key (no Ctrl, no Alt) never
 * fires while the user types in a field; one with a modifier always does. No shortcut runs on a
 * press that saves or that types a character with AltGr.
 */
export function keyAction(
  event: KeyPress &
    Pick<KeyboardEvent, "key"> &
    Partial<Pick<KeyboardEvent, "target" | "getModifierState">>,
  address: Address,
  shortcuts: readonly Shortcut[],
  apple = APPLE,
): KeyAction | undefined {
  if (isSavePress(event) || isAltGrPress(event, apple)) return undefined;
  const pressed = comboOf(event);
  const typing = isTyping(event.target ?? null);
  const shortcut = shortcuts.find(
    (one) => sameKeys(one, pressed) && !(typing && one.ctrl !== true && one.alt !== true),
  );
  return shortcut?.run(address);
}

/** Sends a message or starts a task from a text box; not in the table because it is not a shortcut of the app's own. */
export const sendKeys = (apple = APPLE): string => `${modifiers(apple).ctrl} ENTER`;
export const SEND_KEYS = sendKeys();
/** Saves a file in the editor and a page of the settings; not in the table, as `SEND_KEYS`. */
export const SAVE_KEYS = `${modifiers(APPLE).ctrl} S`;
export const SAVE_REFUSAL = `${SAVE_KEYS} saves.`;
