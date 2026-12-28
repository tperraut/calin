// Choosing the planner: its tool, then its model, then its effort. The tools and models are what
// the server reports; the first choice comes from the settings' defaults. `undefined` is the
// tool's own default, which the server fills in itself.
import type { CreateSessionRequest } from "@calin/client/gen/CreateSessionRequest";
import type { Effort } from "@calin/client/gen/Effort";
import type { FromIssue } from "@calin/client/gen/FromIssue";
import type { PermissionMode } from "@calin/client/gen/PermissionMode";
import type { Role } from "@calin/client/gen/Role";
import type { RunnerInfo } from "@calin/client/gen/RunnerInfo";
import type { Settings } from "@calin/client/gen/Settings";
import { runnerLabel } from "../../model/choices";

export type Planner = {
  runner: string | undefined;
  model: string | undefined;
  effort: Effort | undefined;
};

/** The role a new task's first agent takes unless the user chooses another (the server's rule too). */
const PLANNER = "planner";

/** The role selected first: the planner when the settings have it, else none. */
export function firstRole(settings: Settings | undefined): string | undefined {
  return settings?.roles?.some((role) => role.name === PLANNER) === true ? PLANNER : undefined;
}

/** The user's role while the settings have it (or are not read yet), else the first one. */
export function currentRole(
  settings: Settings | undefined,
  chosen: string | undefined,
): string | undefined {
  const known = settings === undefined || settings.roles?.some((role) => role.name === chosen);
  return chosen !== undefined && known === true ? chosen : firstRole(settings);
}

/**
 * The model and effort chosen for `runner`: the role's own when the role runs on this runner
 * (as the server applies them), else the settings'. A model the runner does not list is dropped.
 */
function defaultsOf(
  runner: RunnerInfo | undefined,
  settings: Settings | undefined,
  role: Role | undefined,
): Pick<Planner, "model" | "effort"> {
  const id = runner?.id;
  if (id === undefined) return { model: undefined, effort: undefined };
  const own = role !== undefined && (role.runner === undefined || role.runner === id);
  const model = (own ? role.model : undefined) ?? settings?.default_models[id];
  return {
    model: runner?.models.some((known) => known.id === model) === true ? model : undefined,
    effort: (own ? role.effort : undefined) ?? settings?.default_efforts?.[id],
  };
}

/**
 * The runner the role names, else the one the settings name, when this server has it; else the
 * server's default (listed first).
 */
export function firstPlanner(
  runners: readonly RunnerInfo[],
  settings: Settings | undefined,
  role?: Role,
): Planner {
  const has = (id: string | null | undefined) => runners.find((runner) => runner.id === id);
  const runner =
    has(role?.runner) ??
    has(settings?.default_runner) ??
    runners.find((one) => one.default) ??
    runners[0];
  return { runner: runner?.id, ...defaultsOf(runner, settings, role) };
}

/**
 * What the page shows and sends: the user's choice, else the first one. A choice kept from before
 * may name a tool or a model this server no longer has; the default then takes its place.
 */
export function currentPlanner(
  runners: readonly RunnerInfo[],
  settings: Settings | undefined,
  role: Role | undefined,
  chosen: Planner | undefined,
): Planner {
  if (chosen === undefined) return firstPlanner(runners, settings, role);
  // The tools are not read yet: there is nothing to check the choice against.
  if (runners.length === 0) return chosen;
  const runner = runners.find((one) => one.id === chosen.runner);
  if (runner === undefined) return firstPlanner(runners, settings, role);
  const known =
    chosen.model === undefined || runner.models.some((model) => model.id === chosen.model);
  return known ? chosen : { ...chosen, model: defaultsOf(runner, settings, role).model };
}

/** Another tool: its models are not the old tool's, so its own defaults replace the choice. */
export function withRunner(
  runners: readonly RunnerInfo[],
  settings: Settings | undefined,
  id: string,
  role?: Role,
): Planner {
  return {
    runner: id,
    ...defaultsOf(
      runners.find((runner) => runner.id === id),
      settings,
      role,
    ),
  };
}

/** "Claude Code · Opus 5.5 · effort high", saying "default" for what the tool chooses itself. */
export function plannerSummary(planner: Planner, runners: readonly RunnerInfo[]): string {
  const runner = runners.find((one) => one.id === planner.runner);
  const model = runner?.models.find((one) => one.id === planner.model);
  return [
    planner.runner === undefined ? "the server's default tool" : runnerLabel(planner.runner),
    planner.model === undefined ? "default model" : (model?.label ?? planner.model),
    `${planner.effort === undefined ? "default effort" : `effort ${planner.effort}`}`,
  ].join(" · ");
}

/** The request that starts the task. The planner picks the repos, so none is sent. */
export function startRequest(input: {
  text: string;
  planner: Planner;
  /** The role chosen on the page; absent leaves the server's rule. */
  role?: string;
  permission: PermissionMode | undefined;
  /** The issues the text links and Calin could read, in order; none sends no list. */
  issues: readonly FromIssue[];
  attachments: readonly string[];
  /** False to wait for the user at a usage limit; the default (on) is not sent. */
  autoResume?: boolean;
  preferences?: CreateSessionRequest["task_preferences"];
  /** True to let the main agent use its advisor; the default (off) is not sent. */
  advisor?: boolean;
}): CreateSessionRequest {
  const { planner } = input;
  return {
    prompt: input.text.trim(),
    repos: [],
    ...(planner.runner === undefined ? {} : { runner: planner.runner }),
    ...(planner.model === undefined ? {} : { model: planner.model }),
    ...(planner.effort === undefined ? {} : { effort: planner.effort }),
    ...(input.role === undefined ? {} : { role: input.role }),
    ...(input.permission === undefined ? {} : { permission_mode: input.permission }),
    ...(input.issues.length === 0 ? {} : { issues: [...input.issues] }),
    ...(input.attachments.length === 0 ? {} : { attachments: [...input.attachments] }),
    ...(input.autoResume === false ? { auto_resume: false } : {}),
    ...(input.preferences?.idle_handoff !== undefined ||
    input.preferences?.check_output !== undefined
      ? { task_preferences: input.preferences }
      : {}),
    ...(input.advisor === true ? { advisor: true } : {}),
  };
}
