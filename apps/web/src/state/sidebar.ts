import { themeChoices, type ThemeChoice } from "../lib/theme";

/** The sidebar's width on a desk, in pixels: dragged or keyed between these (DESIGN.md "Shell"). */
export const SIDEBAR_MIN = 264;
export const SIDEBAR_MAX = 420;
export const SIDEBAR_DEFAULT = 288;

export const clampSidebarWidth = (width: number): number =>
  Math.round(Math.min(SIDEBAR_MAX, Math.max(SIDEBAR_MIN, width)));

type KeyPress = {
  key: string;
  ctrlKey: boolean;
  metaKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
  target: EventTarget | null;
};

/**
 * Ctrl+B (Cmd+B on a Mac) folds the sidebar to its rail and back. Not inside
 * a terminal: Ctrl+B is the shell's (readline, tmux). The editor binds no Mod+B.
 */
export function isFoldShortcut(event: KeyPress, mac: boolean): boolean {
  const mod = mac ? event.metaKey && !event.ctrlKey : event.ctrlKey && !event.metaKey;
  if (!mod || event.altKey || event.shiftKey || event.key.toLowerCase() !== "b") return false;
  const target = event.target;
  return !(target instanceof Element && target.closest(".xterm") !== null);
}

/** Whether this browser runs on a Mac, where Cmd is the modifier of shortcuts. */
export const onMac = (): boolean =>
  typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform);

/** The theme the footer's button moves to: System, Light, Dark, then System again. */
export function nextThemeChoice(choice: ThemeChoice): ThemeChoice {
  const index = themeChoices.findIndex((one) => one.choice === choice);
  return themeChoices[(index + 1) % themeChoices.length].choice;
}
