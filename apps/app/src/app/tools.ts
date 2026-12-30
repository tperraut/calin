// How each tool tab of a task looks. Its own file because it needs both the tools (address.ts) and
// their keys (keys.ts), and keys.ts already imports address.ts.
import type { IconName } from "../ui/icons";
import type { Tool } from "./address";
import { keysFor, type Shortcut } from "./keys";

/** Each tool's name and icon. */
export const TOOL_LOOK: Readonly<Record<Tool, { label: string; icon: IconName }>> = {
  flow: { label: "Flow", icon: "flow" },
  changes: { label: "Changes", icon: "changes" },
  terminal: { label: "Terminal", icon: "terminal" },
  editor: { label: "Editor", icon: "editor" },
  artifacts: { label: "Artifacts", icon: "artifacts" },
};

/** A tool's tooltip: what it is, then its key when it has a shortcut. */
export function toolTooltip(tool: Tool, shortcuts: readonly Shortcut[]): string {
  const words = tool === "flow" ? "Flow: the agents and their messages" : TOOL_LOOK[tool].label;
  return shortcuts.some((one) => one.id === tool)
    ? `${words} · ${keysFor(tool, shortcuts)}`
    : words;
}
