// Choosing the planner: its tool, then its model, then its effort. The tools and models are what
// the server reports; the first choice comes from the settings' defaults. `undefined` is the
// tool's own default, which the server fills in itself.
import type { CreateSessionRequest } from "@calin/client/gen/CreateSessionRequest";
import type { Effort } from "@calin/client/gen/Effort";
import type { FromIssue } from "@calin/client/gen/FromIssue";
import type { PermissionMode } from "@calin/client/gen/PermissionMode";
import type { RunnerInfo } from "@calin/client/gen/RunnerInfo";
import type { Settings } from "@calin/client/gen/Settings";
import { runnerLabel } from "../../model/choices";

export type Planner = {
  runner: string | undefined;
  model: string | undefined;
  effort: Effort | undefined;
};

/** The model and effort the settings choose for `runner`; a model the runner does not list is dropped. */
function defaultsOf(
  runner: RunnerInfo | undefined,
  settings: Settings | undefined,
): Pick<Planner, "model" | "effort"> {
  const id = runner?.id;
  const model = id === undefined ? undefined : settings?.default_models[id];
  return {
    model: runner?.models.some((known) => known.id === model) === true ? model : undefined,
    effort: id === undefined ? undefined : settings?.default_efforts?.[id],
  };
}

/** The runner the settings name when this server has it, else the server's default (listed first). */
export function firstPlanner(
  runners: readonly RunnerInfo[],
  settings: Settings | undefined,
): Planner {
  const named = runners.find((runner) => runner.id === settings?.default_runner);
  const runner = named ?? runners.find((one) => one.default) ?? runners[0];
  return { runner: runner?.id, ...defaultsOf(runner, settings) };
}

/** Another tool: its models are not the old tool's, so its own defaults replace the choice. */
export function withRunner(
  runners: readonly RunnerInfo[],
  settings: Settings | undefined,
  id: string,
): Planner {
  return {
    runner: id,
    ...defaultsOf(
      runners.find((runner) => runner.id === id),
      settings,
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
  permission: PermissionMode | undefined;
  issue: FromIssue | undefined;
  attachments: readonly string[];
}): CreateSessionRequest {
  const { planner } = input;
  return {
    prompt: input.text.trim(),
    repos: [],
    ...(planner.runner === undefined ? {} : { runner: planner.runner }),
    ...(planner.model === undefined ? {} : { model: planner.model }),
    ...(planner.effort === undefined ? {} : { effort: planner.effort }),
    ...(input.permission === undefined ? {} : { permission_mode: input.permission }),
    ...(input.issue === undefined ? {} : { issue: input.issue }),
    ...(input.attachments.length === 0 ? {} : { attachments: [...input.attachments] }),
  };
}
