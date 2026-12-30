// The configuration file: what "Export and import" writes and reads. Pure functions, so the page
// is only the buttons. The browser part goes through `CONFIG_KEYS` and `readConfig` (app/ui.ts);
// the server part is the `Settings` object, whose validation is the server's.
import type { Settings } from "@calin/client/gen/Settings";
import { readConfig } from "../../app/ui";

/** The file format's version. A file with a higher one is refused: it may mean something else. */
export const CONFIG_FORMAT = 1;

/** Plain words for each setting. Typed over every `Settings` field, so a new one needs a label. */
export const SETTING_LABELS: Readonly<Record<keyof Settings, string>> = {
  home_repo: "Home repo",
  scan_roots: "Folders searched for clones",
  clone_root: "Folder for new clones",
  max_parallel: "Tasks at once",
  default_runner: "Default runner",
  default_models: "Default models",
  default_efforts: "Default efforts",
  default_permission_mode: "Default permissions",
  task_preferences: "Idle conversations and recoverable check output",
  github_refresh_minutes: "GitHub read every (minutes)",
  update_check_minutes: "Check for a new Calin every (minutes)",
  home_pull: "Pull the home repo",
  github_project: "GitHub project",
  project_auto_move: "Move project items",
  roles: "Roles",
  lead_role: "Lead role of new tasks",
  max_children: "Children at once",
  max_depth: "Levels of children",
  compaction_threshold_percent: "Suggest compaction above (%)",
  worktree_retention: "Worktree retention",
  fallback: "Fallback order",
};

/** Settings that name a place on one machine: they mean nothing on another. */
export const PATH_SETTINGS: readonly (keyof Settings)[] = ["home_repo", "scan_roots", "clone_root"];

const isSettingKey = (key: string): key is keyof Settings => key in SETTING_LABELS;

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === "object" && value !== null && !Array.isArray(value);

/** `calin-config-2026-12-08.json` */
export const configFileName = (now: Date): string =>
  `calin-config-${now.toISOString().slice(0, 10)}.json`;

/** The file's content: only the parts asked for. */
export function buildConfig(parts: {
  interface?: Record<string, unknown>;
  server?: Settings;
  appVersion?: string;
  now: Date;
}): Record<string, unknown> {
  return {
    calin_config: CONFIG_FORMAT,
    exported_at: parts.now.toISOString(),
    ...(parts.appVersion === undefined ? {} : { app_version: parts.appVersion }),
    ...(parts.interface === undefined ? {} : { interface: parts.interface }),
    ...(parts.server === undefined ? {} : { server: parts.server }),
  };
}

export type ParsedConfig = {
  exportedAt?: string;
  appVersion?: string;
  /** The browser's configuration, already checked by the state's own reader. */
  interface?: Record<string, unknown>;
  /** The server settings as the file has them, not yet checked: the server judges them. */
  server?: Record<string, unknown>;
};

export type ParseResult = { ok: true; config: ParsedConfig } | { ok: false; message: string };

/** Reads a file's text. Nothing is applied here; a refusal says why in words. */
export function parseConfig(text: string): ParseResult {
  let file: unknown;
  try {
    file = JSON.parse(text);
  } catch {
    return { ok: false, message: "This file is not valid JSON, so nothing was read." };
  }
  if (!isRecord(file) || typeof file.calin_config !== "number") {
    return { ok: false, message: "This is not a Calin configuration file." };
  }
  if (file.calin_config > CONFIG_FORMAT) {
    return {
      ok: false,
      message: `This file is version ${file.calin_config}; this Calin reads up to version ${CONFIG_FORMAT}. Update Calin first.`,
    };
  }
  const config: ParsedConfig = {};
  if (typeof file.exported_at === "string") config.exportedAt = file.exported_at;
  if (typeof file.app_version === "string") config.appVersion = file.app_version;
  const layout = readConfig(file.interface);
  if (Object.keys(layout).length > 0) config.interface = layout;
  if (isRecord(file.server)) {
    const known = Object.entries(file.server).filter(([key]) => isSettingKey(key));
    if (known.length > 0) config.server = Object.fromEntries(known);
  }
  if (config.interface === undefined && config.server === undefined) {
    return { ok: false, message: "This file has no configuration Calin can read." };
  }
  return { ok: true, config };
}

export type SettingChange = {
  key: keyof Settings;
  label: string;
  from: string;
  to: string;
  value: unknown;
  /** A path on the machine that exported the file. */
  path: boolean;
};

/** A value in words: what a reader of the preview sees. Text only; it is never HTML. */
export function describeValue(value: unknown): string {
  if (value === undefined || value === null) return "not set";
  if (typeof value === "string") return value === "" ? "empty" : value;
  if (Array.isArray(value) && value.length === 0) return "none";
  if (Array.isArray(value) && value.every((item) => typeof item === "string")) {
    return value.join(", ");
  }
  const text = JSON.stringify(value);
  return text.length > 160 ? `${text.slice(0, 157)}…` : text;
}

const same = (a: unknown, b: unknown) => JSON.stringify(a ?? null) === JSON.stringify(b ?? null);

/** The settings of the file that differ from the current ones, in the settings' own order. */
export function diffSettings(
  current: Settings,
  incoming: Record<string, unknown>,
): SettingChange[] {
  return (Object.keys(SETTING_LABELS) as (keyof Settings)[])
    .filter((key) => key in incoming && !same(current[key], incoming[key]))
    .map((key) => ({
      key,
      label: SETTING_LABELS[key],
      from: describeValue(current[key]),
      to: describeValue(incoming[key]),
      value: incoming[key],
      path: PATH_SETTINGS.includes(key),
    }));
}

/** What to change in the settings: the changes of the checked groups, nothing else. */
export function settingsPatch(
  changes: readonly SettingChange[],
  groups: { others: boolean; paths: boolean },
): Partial<Settings> {
  return Object.fromEntries(
    changes
      .filter((change) => (change.path ? groups.paths : groups.others))
      .map((change) => [change.key, change.value]),
  ) as Partial<Settings>;
}
