// How a key is written: as a tooltip prints it, and as `aria-keyshortcuts` names it.

/** Physical key (`KeyboardEvent.code`) → what a tooltip prints, for the keys that are not a letter or a digit. */
const LABELS: Readonly<Record<string, string>> = {
  ArrowUp: "↑",
  ArrowDown: "↓",
  ArrowLeft: "←",
  ArrowRight: "→",
  Backquote: "`",
  Backslash: "\\",
  BracketLeft: "[",
  BracketRight: "]",
  Comma: ",",
  Equal: "=",
  IntlBackslash: "<",
  Minus: "-",
  Period: ".",
  Quote: "'",
  Semicolon: ";",
  Slash: "/",
  NumpadAdd: "NUM+",
  NumpadDecimal: "NUM.",
  NumpadDivide: "NUM/",
  NumpadMultiply: "NUM*",
  NumpadSubtract: "NUM-",
  Backspace: "BACKSPACE",
  Delete: "DELETE",
  End: "END",
  Enter: "ENTER",
  Home: "HOME",
  Insert: "INSERT",
  PageDown: "PAGEDOWN",
  PageUp: "PAGEUP",
  Space: "SPACE",
  Tab: "TAB",
};

/** A physical key as a tooltip prints it, on a US keyboard: `KeyK` is "K", `ArrowUp` is "↑". */
export const keyLabel = (code: string): string =>
  LABELS[code] ?? code.replace(/^(?:Key|Digit)(?=.$)/, "").replace(/^Numpad(?=\d$)/, "NUM");

/** What a tooltip prints → its name in `aria-keyshortcuts`, where the two differ. */
const ARIA_NAMES: Readonly<Record<string, string>> = {
  CTRL: "Control",
  ALT: "Alt",
  SHIFT: "Shift",
  "⌘": "Meta",
  "⌥": "Alt",
  "⇧": "Shift",
  "+": "Plus",
  // The keys named by a word or an arrow have their `code` as their name.
  ...Object.fromEntries(
    Object.entries(LABELS)
      .filter(([, label]) => /^(?:[A-Z]{2,}|[↑↓←→])$/.test(label))
      .map(([code, label]) => [label, code]),
  ),
};

const ariaKey = (label: string): string => {
  const key = label.replace(/^NUM(?=.$)/, "");
  return ARIA_NAMES[key] ?? key;
};

/** Keys as a tooltip prints them ("CTRL K") → the value of `aria-keyshortcuts` ("Control+K"). */
export const ariaKeys = (shortcut: string | undefined): string | undefined =>
  shortcut?.split(" ").map(ariaKey).join("+");
