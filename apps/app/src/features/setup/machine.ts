// What the server says about this machine's set-up: its repos, its runners, its settings. The
// set-up page, the empty states and the new-task form read it. A runner is the tool that plays
// an agent (Claude Code, Codex); the server always has the mock runner, so "no tool" is no
// runner other than the mock outside dry run.
import type { Api } from "@calin/client/api/http";
import type { Health } from "@calin/client/gen/Health";
import type { Repo } from "@calin/client/gen/Repo";
import type { RunnerInfo } from "@calin/client/gen/RunnerInfo";
import type { Settings } from "@calin/client/gen/Settings";
import { createSignal, onSettled, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";

export type MachineApi = Pick<Api, "listRepos" | "listRunners" | "getSettings">;

export type Machine = ReturnType<typeof createMachine>;

/** The runners that run real agents: in dry run the mock is what plays them, so it counts. */
export const realRunners = (runners: readonly RunnerInfo[], health: Health | undefined) =>
  health?.dry_run === true ? runners : runners.filter((runner) => runner.id !== "mock");

/** Repos the user added: the home repo alone is where sessions start, not work to do in. */
export const workRepos = (repos: readonly Repo[]): Repo[] => repos.filter((repo) => !repo.home);

export function createMachine(api: MachineApi) {
  const [repos, setRepos] = createSignal<readonly Repo[] | undefined>();
  const [runners, setRunners] = createSignal<readonly RunnerInfo[] | undefined>();
  const [settings, setSettings] = createSignal<Settings | undefined>();
  const [problem, setProblem] = createSignal<string | undefined>();
  const read = async (): Promise<void> => {
    const [repoList, runnerList, current] = await Promise.allSettled([
      api.listRepos(),
      api.listRunners(),
      api.getSettings(),
    ]);
    if (repoList.status === "fulfilled") setRepos(repoList.value);
    if (runnerList.status === "fulfilled") setRunners(runnerList.value);
    if (current.status === "fulfilled") setSettings(current.value);
    const failed = [repoList, runnerList, current].find((one) => one.status === "rejected");
    setProblem(failed === undefined ? undefined : messageOf(failed.reason));
  };
  return {
    /** The registered repos, the home repo first; `undefined` until read. */
    repos,
    runners,
    settings,
    /** Why the last read failed, when it did. */
    problem,
    /** Reads all three again. */
    refresh: read,
    /** Applies a list the caller got itself (after a repo was added). */
    setRepos,
    setSettings,
  };
}

/** The machine's state, read once when the screen shows. */
export function useMachine(): Machine {
  const { api } = useContext(AppDataContext);
  const machine = createMachine(api);
  onSettled(() => void machine.refresh());
  return machine;
}

/**
 * How many things Doctor would flag, from what the server reports (`GET /health`, `/runners`):
 * GitHub that cannot be used, and a coding tool that failed its probe or is not signed in.
 * The server has no Doctor route; Doctor's own page may check more.
 */
export function doctorWarnings(
  health: Health | undefined,
  runners: readonly RunnerInfo[] | undefined,
): number {
  const github = health?.github_problem == null ? 0 : 1;
  const tools = realRunners(runners ?? [], health).filter(
    (runner) => runner.problem !== null || runner.signed_in === false,
  );
  return github + tools.length;
}

/** Whether Calin has nothing to work with yet: no repo added, or no coding tool. */
export function needsSetup(machine: Machine, health: Health | undefined): boolean {
  const repos = machine.repos();
  const runners = machine.runners();
  const noRepo = repos !== undefined && workRepos(repos).length === 0;
  const noTool =
    runners !== undefined && health !== undefined && realRunners(runners, health).length === 0;
  return noRepo || noTool;
}
