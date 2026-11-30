// Keyboard shortcuts: workspace spec, section 3. One registry of commands;
// every key handler of the app reads its binding from here. Pure.

/** Where a command means something: anywhere, on a session's page, or in the workflow editor. */
export type CommandScope = "global" | "session" | "editor";

export type CommandId =
  | "palette"
  | "new-session"
  | "fold-sidebar"
  | "next-session"
  | "previous-session"
  | "next-waiting"
  | "previous-waiting"
  | "panel-transcript"
  | "panel-changes"
  | "panel-files"
  | "panel-terminal"
  | "panel-graph"
  | "focus-message"
  | "send"
  | "stop-agent"
  | "allow-permission"
  | "deny-permission"
  | "open-work"
  | "open-automations"
  | "open-usage"
  | "open-settings"
  | "undo"
  | "redo";

export type CommandSpec = {
  id: CommandId;
  label: string;
  /** A chord ("Mod+K", "Alt+Shift+ArrowDown"); `null` for none. */
  key: string | null;
  scope: CommandScope;
  /** True when a text field keeps the chord for itself: its own undo, not the page's. */
  fieldsKeep?: boolean;
};

/**
 * Every command, in the order Settings and the palette list them. `Mod` is
 * Ctrl, or Cmd on a Mac. Plain Ctrl+letter is the browser's or the shell's,
 * so most defaults take Alt.
 */
export const COMMANDS: readonly CommandSpec[] = [
  { id: "palette", label: "Open the command palette", key: "Mod+K", scope: "global" },
  { id: "new-session", label: "New session", key: "Alt+N", scope: "global" },
  { id: "fold-sidebar", label: "Fold or unfold the sidebar", key: "Mod+B", scope: "global" },
  { id: "next-session", label: "Next session", key: "Alt+ArrowDown", scope: "global" },
  { id: "previous-session", label: "Previous session", key: "Alt+ArrowUp", scope: "global" },
  {
    id: "next-waiting",
    label: "Next session that needs you",
    key: "Alt+Shift+ArrowDown",
    scope: "global",
  },
  {
    id: "previous-waiting",
    label: "Previous session that needs you",
    key: "Alt+Shift+ArrowUp",
    scope: "global",
  },
  { id: "panel-transcript", label: "Show the transcript", key: "Alt+1", scope: "session" },
  { id: "panel-changes", label: "Show changes", key: "Alt+2", scope: "session" },
  { id: "panel-files", label: "Show files", key: "Alt+3", scope: "session" },
  { id: "panel-terminal", label: "Show the terminal", key: "Alt+4", scope: "session" },
  { id: "panel-graph", label: "Show the graph", key: "Alt+5", scope: "session" },
  { id: "focus-message", label: "Focus the message box", key: "Alt+M", scope: "session" },
  { id: "send", label: "Send the message", key: "Mod+Enter", scope: "session" },
  { id: "stop-agent", label: "Stop the agent", key: "Alt+Shift+S", scope: "session" },
  { id: "allow-permission", label: "Allow the pending request", key: "Alt+A", scope: "session" },
  { id: "deny-permission", label: "Deny the pending request", key: "Alt+D", scope: "session" },
  { id: "open-work", label: "Open Work", key: "Alt+W", scope: "global" },
  { id: "open-automations", label: "Open Automations", key: "Alt+Shift+A", scope: "global" },
  { id: "open-usage", label: "Open Usage", key: "Alt+U", scope: "global" },
  { id: "open-settings", label: "Open Settings", key: "Alt+Comma", scope: "global" },
  { id: "undo", label: "Undo the last edit", key: "Mod+Z", scope: "editor", fieldsKeep: true },
  { id: "redo", label: "Redo", key: "Mod+Shift+Z", scope: "editor", fieldsKeep: true },
];

export const commandSpec = (id: CommandId): CommandSpec | undefined =>
  COMMANDS.find((command) => command.id === id);

/** The bindings in effect: the defaults, with what the reader changed on top. */
export type Bindings = Readonly<Record<CommandId, string | null>>;
export type Overrides = Partial<Record<CommandId, string | null>>;

export function bindingsOf(overrides: Overrides): Bindings {
  const entries = COMMANDS.map(
    (command) =>
      [
        command.id,
        command.id in overrides ? (overrides[command.id] ?? null) : command.key,
      ] as const,
  );
  return Object.fromEntries(entries) as Bindings;
}

/** Only known commands, and chords or `null`: what storage holds may come from another build. */
export function overridesFrom(stored: unknown): Overrides {
  if (typeof stored !== "object" || stored === null) return {};
  const overrides: Overrides = {};
  for (const command of COMMANDS) {
    const value = (stored as Record<string, unknown>)[command.id];
    if (value === null || (typeof value === "string" && isChord(value)))
      overrides[command.id] = value;
  }
  return overrides;
}

const MODIFIERS = ["Mod", "Ctrl", "Meta", "Alt", "Shift"] as const;

/** A chord has one key after its modifiers, in this order. */
export function isChord(text: string): boolean {
  const parts = text.split("+");
  const key = parts.pop();
  if (key === undefined || key === "" || (MODIFIERS as readonly string[]).includes(key))
    return false;
  let last = -1;
  for (const part of parts) {
    const at = (MODIFIERS as readonly string[]).indexOf(part);
    if (at <= last) return false;
    last = at;
  }
  return true;
}

const ALONE: ReadonlySet<string> = new Set([
  "Control",
  "Shift",
  "Alt",
  "Meta",
  "OS",
  "Dead",
  "Unidentified",
]);
const PUNCTUATION: ReadonlySet<string> = new Set(["Comma", "Period", "Slash"]);

/** A letter, a digit or a punctuation key, named from its physical code. */
function codeName(code: string): string | undefined {
  if (/^Key[A-Z]$/.test(code)) return code.slice(3);
  if (/^Digit[0-9]$/.test(code)) return code.slice(5);
  return PUNCTUATION.has(code) ? code : undefined;
}

const PUNCTUATION_KEYS: Readonly<Record<string, string>> = {
  ",": "Comma",
  ".": "Period",
  "/": "Slash",
};

/**
 * The key part of a chord. The letter the layout prints, when it is a plain one, so the key
 * marked A is "A" on AZERTY too; the physical key when a modifier turned it into another
 * character, as Option does on a Mac (Option+P is "π"), or into a dead key.
 */
function keyName(event: KeyEventLike): string | undefined {
  if (/^[a-zA-Z0-9]$/.test(event.key)) return event.key.toUpperCase();
  const punctuation = PUNCTUATION_KEYS[event.key];
  if (punctuation !== undefined) return punctuation;
  const byCode = codeName(event.code ?? "");
  if (byCode !== undefined) return byCode;
  if (ALONE.has(event.key)) return undefined;
  if (event.key === " ") return "Space";
  return event.key.length === 1 ? event.key.toUpperCase() : event.key;
}

export type KeyEventLike = {
  key: string;
  code?: string;
  ctrlKey: boolean;
  metaKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
};

/** The chord an event is, or `undefined` for a modifier on its own. */
export function chordOf(event: KeyEventLike, mac: boolean): string | undefined {
  const key = keyName(event);
  if (key === undefined) return undefined;
  const held: [boolean, string][] = [
    [mac ? event.metaKey : event.ctrlKey, "Mod"],
    [mac && event.ctrlKey, "Ctrl"],
    [!mac && event.metaKey, "Meta"],
    [event.altKey, "Alt"],
    [event.shiftKey, "Shift"],
  ];
  return [...held.filter(([down]) => down).map(([, name]) => name), key].join("+");
}

const hasModifier = (chord: string): boolean => /^(Mod|Ctrl|Meta|Alt)\+/.test(chord);

const keyWords: Record<string, string> = {
  ArrowUp: "↑",
  ArrowDown: "↓",
  ArrowLeft: "←",
  ArrowRight: "→",
  Comma: ",",
  Period: ".",
  Slash: "/",
  Enter: "Enter",
};

const MODIFIER_WORDS: Record<string, string> = {
  Mod: "Ctrl",
  Alt: "Alt",
  Shift: "Shift",
  Ctrl: "Ctrl",
  Meta: "Win",
};
const MAC_MODIFIERS: Record<string, string> = {
  Mod: "⌘",
  Alt: "⌥",
  Shift: "⇧",
  Ctrl: "⌃",
  Meta: "Win",
};

/** A chord as the reader knows it: "Ctrl+K", or "⌘K" on a Mac. */
export function keyLabel(chord: string | null, mac: boolean): string {
  if (chord === null) return "";
  const words = mac ? MAC_MODIFIERS : MODIFIER_WORDS;
  const parts = chord.split("+").map((part) => words[part] ?? keyWords[part] ?? part);
  return parts.join(mac ? "" : "+");
}

/** "Send (Ctrl+Enter)": a control's tooltip with its key, when it has one. */
export const withKey = (label: string, chord: string | null, mac: boolean): string =>
  chord === null ? label : `${label} (${keyLabel(chord, mac)})`;

/** Commands that share a chord, by chord. */
export function conflicts(bindings: Bindings): Map<string, CommandId[]> {
  const byChord = new Map<string, CommandId[]>();
  for (const command of COMMANDS) {
    const chord = bindings[command.id];
    if (chord === null) continue;
    byChord.set(chord, [...(byChord.get(chord) ?? []), command.id]);
  }
  return new Map([...byChord].filter(([, ids]) => ids.length > 1));
}

/** Where a key press lands: the terminal, a field being typed in, or anywhere else. */
export type KeyPlace = "terminal" | "typing" | "page";

export function placeOf(target: EventTarget | null): KeyPlace {
  if (!(target instanceof Element)) return "page";
  if (target.closest(".xterm") !== null) return "terminal";
  const typing = target.closest(
    "input, textarea, select, [contenteditable=''], [contenteditable='true'], .cm-editor",
  );
  return typing === null ? "page" : "typing";
}

/**
 * Whether a chord may fire where it was pressed. In a field, only chords with
 * a modifier: a bare key is typing. In the terminal, only what the shell does
 * not own: it reads Ctrl and Alt combinations (readline, tmux), so only Cmd
 * on a Mac, or Ctrl or Alt with Shift elsewhere.
 */
export function firesIn(
  place: KeyPlace,
  chord: string,
  event: KeyEventLike,
  fieldsKeep = false,
): boolean {
  if (place === "page") return true;
  if (!hasModifier(chord) || fieldsKeep) return false;
  if (place === "typing") return true;
  const shellOwns = (event.ctrlKey || event.altKey) && !event.shiftKey && !event.metaKey;
  return !shellOwns;
}

/** The command bound to `chord`, the first one in the registry when several share it. */
export function commandFor(chord: string, bindings: Bindings): CommandId | undefined {
  return COMMANDS.find((command) => bindings[command.id] === chord)?.id;
}

/** How well `query` matches `text`: higher is better, `undefined` for no match. Letters in order. */
export function fuzzyScore(query: string, text: string): number | undefined {
  const wanted = query.trim().toLowerCase();
  if (wanted === "") return 0;
  const hay = text.toLowerCase();
  const at = hay.indexOf(wanted);
  if (at !== -1) return 1000 - at;
  let score = 0;
  let from = 0;
  let previous = -2;
  for (const letter of wanted) {
    if (letter === " ") continue;
    const found = hay.indexOf(letter, from);
    if (found === -1) return undefined;
    score += found === previous + 1 ? 5 : 1;
    previous = found;
    from = found + 1;
  }
  return score;
}
