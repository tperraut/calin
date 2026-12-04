// How each tool tab of a task looks. Its own file because it needs both the tools (address.ts) and
// their keys (keys.ts), and keys.ts already imports address.ts.
import type { IconName } from "../ui/icons";
import { TOOLS, type Tool } from "./address";
import { SHORTCUTS, keysFor } from "./keys";

/** The tab's name and icon, and what its tooltip says before the key. */
const WORDS: Readonly<Record<Tool, { label: string; icon: IconName; tip: string }>> = {
  flow: { label: "Flow", icon: "flow", tip: "Flow: the agents and their messages" },
  changes: { label: "Changes", icon: "changes", tip: "Changes" },
  ship: { label: "Ship", icon: "ship", tip: "Ship: ready, review, merge, deploy" },
  terminal: { label: "Terminal", icon: "terminal", tip: "Terminal" },
  editor: { label: "Editor", icon: "editor", tip: "Editor" },
  artifacts: { label: "Artifacts", icon: "artifacts", tip: "Artifacts" },
};

/** A tool's tooltip: what it is, then its key from the shortcut table when it has one. */
const tooltipOf = (tool: Tool): string =>
  SHORTCUTS.some((one) => one.id === tool)
    ? `${WORDS[tool].tip} · ${keysFor(tool)}`
    : WORDS[tool].tip;

/** Each tool's name, icon and tooltip. */
export const TOOL_LOOK = Object.fromEntries(
  TOOLS.map((tool) => [
    tool,
    { label: WORDS[tool].label, icon: WORDS[tool].icon, tooltip: tooltipOf(tool) },
  ]),
) as Readonly<Record<Tool, { label: string; icon: IconName; tooltip: string }>>;
