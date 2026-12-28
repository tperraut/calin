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

export function useRunners() {
  const { api } = useContext(AppDataContext);
  const [runners, setRunners] = createSignal<readonly RunnerInfo[]>([]);
  onSettled(() => {
    api.listRunners().then(setRunners, () => undefined);
  });
  return runners;
}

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
  const updateRepo = (id: string, reply: readonly Repo[]): void => {
    const updated = reply.find((repo) => repo.id === id);
    if (updated === undefined) return;
    setRepos((now) => now?.map((repo) => (repo.id === id ? updated : repo)));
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
    /** Takes one repo from a list a request about it returned: the others may have changed since. */
    updateRepo,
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

/** Whether Calin has nothing to work with yet: no repo added, or no coding tool. */
export function needsSetup(machine: Machine, health: Health | undefined): boolean {
  const repos = machine.repos();
  const runners = machine.runners();
  const noRepo = repos !== undefined && workRepos(repos).length === 0;
  const noTool =
    runners !== undefined && health !== undefined && realRunners(runners, health).length === 0;
  return noRepo || noTool;
}
