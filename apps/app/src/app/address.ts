// Every view of the app has an address (docs/guide.md, "Addresses of the new app"). What the
// user looks at — view, task, tool, agent, right-panel tab, preview — is in the URL, so back
// and forward return exactly where they were. Paths are built and read only here.
import type { UsageBy } from "@calin/client/gen/UsageBy";

/** The tools of a task, in the order of their tabs. */
export const TOOLS = ["flow", "changes", "terminal", "editor", "artifacts"] as const;
export type Tool = (typeof TOOLS)[number];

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
  "browser",
  "notifications",
  "appearance",
  "shortcuts",
  "export",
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
  browser: "This browser",
  notifications: "Notifications",
  appearance: "Appearance",
  shortcuts: "Shortcuts",
  export: "Export and import",
};

/** The periods of the Usage page; "all" starts at the first record. */
export const USAGE_PERIODS = ["today", "7", "30", "90", "all"] as const;
export type UsagePeriod = (typeof USAGE_PERIODS)[number];
export const USAGE_MEASURES = ["cost", "tokens"] as const;
export type UsageMeasure = (typeof USAGE_MEASURES)[number];
/** What the groups of the Usage page are; the address calls a session a "task". */
export const USAGE_GROUPS = ["day", "session", "repo", "runner", "model", "role"] as const;
const USAGE_GROUP_NAME: Readonly<Record<UsageBy, string>> = {
  day: "day",
  session: "task",
  repo: "repo",
  runner: "runner",
  model: "model",
  role: "role",
};

/** What the Usage page shows: the period, the grouping, the measure and the filters. */
export type UsageView = {
  period: UsagePeriod;
  by: UsageBy;
  measure: UsageMeasure;
  /** The values kept, per filter; none means no filter. `~` is "none" (no repo, no role). */
  repo: readonly string[];
  runner: readonly string[];
  model: readonly string[];
  role: readonly string[];
};
export const FILTERS = ["repo", "runner", "model", "role"] as const;
export type UsageFilter = (typeof FILTERS)[number];

export const DEFAULT_USAGE_VIEW: UsageView = {
  period: "7",
  by: "day",
  measure: "cost",
  repo: [],
  runner: [],
  model: [],
  role: [],
};

/** The address's search part for a view; what is the default is left out. */
function usageQuery(view: UsageView): string {
  const list = (values: readonly string[]) => (values.length === 0 ? undefined : values.join(","));
  const differs = <K extends keyof UsageView>(key: K) =>
    view[key] === DEFAULT_USAGE_VIEW[key] ? undefined : String(view[key]);
  return query({
    period: differs("period"),
    by: view.by === DEFAULT_USAGE_VIEW.by ? undefined : USAGE_GROUP_NAME[view.by],
    measure: differs("measure"),
    repo: list(view.repo),
    runner: list(view.runner),
    model: list(view.model),
    role: list(view.role),
  });
}

function parseUsageView(params: URLSearchParams): UsageView {
  const one = <T extends string>(values: readonly T[], key: string, fallback: T): T => {
    const value = params.get(key) ?? undefined;
    return isOneOf(values, value) ? value : fallback;
  };
  const list = (key: string): string[] =>
    (params.get(key) ?? "").split(",").filter((value) => value !== "");
  const named = params.get("by") === "task" ? "session" : params.get("by");
  return {
    period: one(USAGE_PERIODS, "period", DEFAULT_USAGE_VIEW.period),
    by: isOneOf(USAGE_GROUPS, named ?? undefined) ? (named as UsageBy) : DEFAULT_USAGE_VIEW.by,
    measure: one(USAGE_MEASURES, "measure", DEFAULT_USAGE_VIEW.measure),
    repo: list("repo"),
    runner: list("runner"),
    model: list("model"),
    role: list("role"),
  };
}

/** Where the user is: what the URL says, checked. */
export type Address =
  | { view: "inbox" }
  | { view: "artifact"; task: string; open: string }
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
      /**
       * A pull request or an issue open at full size over the task, without leaving it:
       * `<owner>/<repo>/<number>`, as the GitHub page's `preview`. At most one of the two.
       */
      pull?: string;
      issue?: string;
    }
  | {
      view: "github";
      list: GithubList;
      preview?: string;
      /** The preview is open at full size over the page (`?full=1`); only with a `preview`. */
      full?: boolean;
    }
  | { view: "new"; text?: string }
  | { view: "archived" }
  | { view: "setup" }
  | { view: "search" }
  /** A shell in the home repo, owned by no task. */
  | { view: "terminal" }
  | {
      view: "settings";
      page?: SettingsPage;
      usage?: UsageView;
      /** On Agents: the entry open at full size, `<kind>/<source>/<name>` (catalogEntry.ts). */
      open?: string;
    }
  /** Pairs this browser; a pairing link carries its code in the fragment, which no route reads. */
  | { view: "pair" }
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
    case "artifact":
      return `/tasks/${segment(address.task)}/artifacts/view${query({ open: address.open })}`;
    case "task": {
      const tool = address.tool === "flow" ? "" : `/${address.tool}`;
      const panel = address.panel === "info" ? undefined : address.panel;
      const extra = {
        agent: address.agent,
        panel,
        file: address.file,
        repo: address.repo,
        pull: address.pull,
        issue: address.pull === undefined ? address.issue : undefined,
      };
      return `/tasks/${segment(address.task)}${tool}${query(extra)}`;
    }
    case "github":
      return `/github/${address.list}${query({
        preview: address.preview,
        full: address.preview !== undefined && address.full === true ? "1" : undefined,
      })}`;
    case "settings":
      if (address.page === undefined) return "/settings";
      return `/settings/${address.page}${address.usage === undefined ? query({ open: address.open }) : usageQuery(address.usage)}`;
    case "new":
      return `/new${query({ text: address.text })}`;
    case "components":
      return "/dev/components";
    default:
      return `/${address.view}`;
  }
}

/** Whether `address` shows `task`, whichever tool. */
export function showsTask(
  address: Address | undefined,
  task: string,
): address is Extract<Address, { view: "task" }> {
  return address?.view === "task" && address.task === task;
}

/**
 * A task's address, keeping the panel and agent of `from` when it is the same task. The Changes
 * tool opens with the right panel on its Changes tab: the list of files beside the diff.
 */
export function taskHref(task: string, tool: Tool = "flow", from?: Address): string {
  const same = showsTask(from, task) ? from : undefined;
  return href({
    view: "task",
    task,
    tool,
    agent: tool === "flow" ? same?.agent : undefined,
    panel: tool === "changes" ? "changes" : (same?.panel ?? "info"),
  });
}

/**
 * Where a tool of the task's own bar (its tab, its shortcut) goes. As `taskHref`, except that
 * Flow always goes to the graph: from an agent's conversation, the tab is the way back.
 */
export function toolHref(task: string, tool: Tool, from: Address): string {
  return taskHref(task, tool, from.view === "task" ? { ...from, agent: undefined } : from);
}

export function decodePath(path: string): string {
  try {
    return decodeURIComponent(path);
  } catch {
    return path;
  }
}

/** Reads an address; anything the app does not know reads as `unknown`. */
export function parseAddress(pathname: string, search: string): Address {
  const parts = pathname
    .split("/")
    .filter((part) => part !== "")
    .map(decodePath);
  const params = new URLSearchParams(search);
  const optional = (key: string) => params.get(key) ?? undefined;
  const [first, second, third] = parts;
  if (parts.length === 0) return { view: "inbox" };
  if (first === "tasks" && third === "artifacts" && parts[3] === "view" && parts.length === 4) {
    const open = optional("open");
    return open ? { view: "artifact", task: second, open } : { view: "unknown" };
  }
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
      pull: optional("pull"),
      issue: optional("pull") === undefined ? optional("issue") : undefined,
    };
  }
  if (first === "github" && parts.length === 2 && isOneOf(GITHUB_LISTS, second)) {
    const preview = optional("preview");
    const full = preview !== undefined && optional("full") === "1";
    return { view: "github", list: second, preview, full: full ? true : undefined };
  }
  if (first === "settings" && parts.length <= 2) {
    if (second === undefined) return { view: "settings" };
    if (!isOneOf(SETTINGS_PAGES, second)) return { view: "unknown" };
    if (second === "usage") {
      return { view: "settings", page: second, usage: parseUsageView(params) };
    }
    const open = second === "agents" ? optional("open") : undefined;
    return open === undefined
      ? { view: "settings", page: second }
      : { view: "settings", page: second, open };
  }
  if (first === "dev" && second === "components" && parts.length === 2)
    return { view: "components" };
  if (first === "new" && parts.length === 1) return { view: "new", text: optional("text") };
  if (
    parts.length === 1 &&
    isOneOf(["archived", "setup", "search", "terminal", "pair"] as const, first)
  ) {
    return { view: first };
  }
  return { view: "unknown" };
}
