// Every view of the app has an address (docs/guide.md, "Addresses of the new app"). What the
// user looks at — view, task, tool, agent, right-panel tab, preview — is in the URL, so back
// and forward return exactly where they were. Paths are built and read only here.
import type { IconName } from "../ui/icons";

/** The tools of a task, in the order of their tabs. */
export const TOOLS = ["flow", "changes", "ship", "terminal", "editor", "artifacts"] as const;
export type Tool = (typeof TOOLS)[number];

/** How each tool tab looks: its name, icon and tooltip (with its key, when it has one). */
export const TOOL_LOOK: Readonly<Record<Tool, { label: string; icon: IconName; tooltip: string }>> =
  {
    flow: { label: "Flow", icon: "flow", tooltip: "Flow: the agents and their messages" },
    changes: { label: "Changes", icon: "changes", tooltip: "Changes · ALT C" },
    ship: { label: "Ship", icon: "ship", tooltip: "Ship: ready, review, merge, deploy · ALT S" },
    terminal: { label: "Terminal", icon: "terminal", tooltip: "Terminal · ALT T" },
    editor: { label: "Editor", icon: "editor", tooltip: "Editor" },
    artifacts: { label: "Artifacts", icon: "artifacts", tooltip: "Artifacts" },
  };

/** The tabs of the right panel. */
export const PANELS = ["info", "changes", "files", "agents"] as const;
export type Panel = (typeof PANELS)[number];

export const PANEL_LABEL: Readonly<Record<Panel, string>> = {
  info: "Info",
  changes: "Changes",
  files: "Files",
  agents: "Agents",
};

/** The lists of the GitHub view. */
export const GITHUB_LISTS = ["issues", "pulls", "deployments"] as const;
export type GithubList = (typeof GITHUB_LISTS)[number];

export const GITHUB_LABEL: Readonly<Record<GithubList, string>> = {
  issues: "My issues",
  pulls: "Pull requests",
  deployments: "Deployments",
};

/** The settings pages, grouped as the settings menu shows them. */
export const SETTINGS_PAGES = [
  "projects",
  "agents",
  "worktrees",
  "behaviour",
  "scheduled",
  "connectors",
  "doctor",
  "usage",
  "notifications",
  "appearance",
  "shortcuts",
] as const;
export type SettingsPage = (typeof SETTINGS_PAGES)[number];

export const SETTINGS_LABEL: Readonly<Record<SettingsPage, string>> = {
  projects: "Projects and repos",
  agents: "Agents",
  worktrees: "Worktrees",
  behaviour: "Behaviour",
  scheduled: "Scheduled tasks",
  connectors: "Connectors",
  doctor: "Doctor",
  usage: "Usage",
  notifications: "Notifications",
  appearance: "Appearance",
  shortcuts: "Shortcuts",
};

/** Where the user is: what the URL says, checked. */
export type Address =
  | { view: "inbox" }
  | {
      view: "task";
      task: string;
      tool: Tool;
      agent?: string;
      panel: Panel;
      /** On Changes and Editor: the open file, `<repo name>/<path in the repo>`. */
      file?: string;
      /** On Terminal: the worktree, by its repo name. */
      repo?: string;
    }
  | { view: "github"; list: GithubList; preview?: string }
  | { view: "new"; text?: string }
  | { view: "archived" }
  | { view: "setup" }
  | { view: "search" }
  | { view: "settings"; page?: SettingsPage }
  | { view: "components" }
  | { view: "unknown" };

const isOneOf = <T extends string>(values: readonly T[], value: string | undefined): value is T =>
  value !== undefined && (values as readonly string[]).includes(value);

const segment = (value: string): string => encodeURIComponent(value);

function query(pairs: Record<string, string | undefined>): string {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(pairs)) if (value !== undefined) params.set(key, value);
  const text = params.toString();
  return text === "" ? "" : `?${text}`;
}

/** The address of a view. Defaults are left out, so one view has one address. */
export function href(address: Address): string {
  switch (address.view) {
    case "inbox":
    case "unknown":
      return "/";
    case "task": {
      const tool = address.tool === "flow" ? "" : `/${address.tool}`;
      const panel = address.panel === "info" ? undefined : address.panel;
      const extra = { agent: address.agent, panel, file: address.file, repo: address.repo };
      return `/tasks/${segment(address.task)}${tool}${query(extra)}`;
    }
    case "github":
      return `/github/${address.list}${query({ preview: address.preview })}`;
    case "settings":
      return address.page === undefined ? "/settings" : `/settings/${address.page}`;
    case "new":
      return `/new${query({ text: address.text })}`;
    case "components":
      return "/dev/components";
    default:
      return `/${address.view}`;
  }
}

/**
 * A task's address, keeping the panel and agent of `from` when it is the same task. The Changes
 * tool opens with the right panel on its Changes tab: the list of files beside the diff.
 */
export function taskHref(task: string, tool: Tool = "flow", from?: Address): string {
  const same = from?.view === "task" && from.task === task ? from : undefined;
  return href({
    view: "task",
    task,
    tool,
    agent: tool === "flow" ? same?.agent : undefined,
    panel: tool === "changes" ? "changes" : (same?.panel ?? "info"),
  });
}

/** Reads an address; anything the app does not know reads as `unknown`. */
export function parseAddress(pathname: string, search: string): Address {
  const parts = pathname
    .split("/")
    .filter((part) => part !== "")
    .map((part) => {
      try {
        return decodeURIComponent(part);
      } catch {
        return part;
      }
    });
  const params = new URLSearchParams(search);
  const optional = (key: string) => params.get(key) ?? undefined;
  const [first, second, third] = parts;
  if (parts.length === 0) return { view: "inbox" };
  if (first === "tasks" && second !== undefined && parts.length <= 3) {
    const tool = third ?? "flow";
    if (!isOneOf(TOOLS, tool)) return { view: "unknown" };
    const panel = optional("panel") ?? "info";
    return {
      view: "task",
      task: second,
      tool,
      agent: optional("agent"),
      panel: isOneOf(PANELS, panel) ? panel : "info",
      file: optional("file"),
      repo: optional("repo"),
    };
  }
  if (first === "github" && parts.length === 2 && isOneOf(GITHUB_LISTS, second)) {
    return { view: "github", list: second, preview: optional("preview") };
  }
  if (first === "settings" && parts.length <= 2) {
    if (second === undefined) return { view: "settings" };
    return isOneOf(SETTINGS_PAGES, second)
      ? { view: "settings", page: second }
      : { view: "unknown" };
  }
  if (first === "dev" && second === "components" && parts.length === 2)
    return { view: "components" };
  if (first === "new" && parts.length === 1) return { view: "new", text: optional("text") };
  if (parts.length === 1 && isOneOf(["archived", "setup", "search"] as const, first)) {
    return { view: first };
  }
  return { view: "unknown" };
}
