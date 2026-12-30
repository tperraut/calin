import type { Api } from "@calin/client/api/http";
import type { BrowserStatus } from "@calin/client/gen/BrowserStatus";
import type { GcloudStatus } from "@calin/client/gen/GcloudStatus";
import type { Health } from "@calin/client/gen/Health";
import type { ProjectView } from "@calin/client/gen/ProjectView";
import type { Repo } from "@calin/client/gen/Repo";
import type { RunnerInfo } from "@calin/client/gen/RunnerInfo";
import { createSignal } from "solid-js";
import { runnerLabel } from "../../model/choices";
import { sentenceOf } from "../github/model";

export type CheckLevel = "ok" | "warning" | "error" | "unknown" | "checking";

export type Check = {
  id: string;
  name: string;
  level: CheckLevel;
  /** What was found, in a short sentence. */
  result: string;
  /** What to do about it, when there is something to do. */
  fix?: string;
  /** A command to run on the computer where Calin runs, when one fixes it. */
  command?: string;
  /** A button the page shows beside the check, that does the fix from here. */
  action?: "gcloud-sign-in";
};

type ProjectResult = ProjectView | "checking" | "failed";

export type DoctorInputs = {
  health?: Health;
  gcloud?: GcloudStatus;
  runners?: readonly RunnerInfo[];
  repos?: readonly Repo[];
  browser?: BrowserStatus;
  /** `GET /project`: slow on a big project, so it arrives after the other answers. */
  project?: ProjectResult;
};

function runnerCheck(runner: RunnerInfo, dryRun: boolean): Check {
  const name = runnerLabel(runner.id);
  const id = `runner-${runner.id}`;
  if (dryRun && runner.id === "mock") {
    return { id, name, level: "ok", result: "The mock runner plays every agent (dry run)." };
  }
  if (runner.problem !== null) {
    return {
      id,
      name,
      level: "warning",
      result: runner.problem,
      fix: "Fix it on the computer where Calin runs, then check again.",
    };
  }
  if (runner.signed_in === false) {
    return {
      id,
      name,
      level: "warning",
      result: "Found, but not signed in.",
      fix: "Sign in on the computer where Calin runs, then check again.",
    };
  }
  return {
    id,
    name,
    level: "ok",
    result: runner.signed_in === true ? "Found and signed in." : "Found. Sign-in is not known.",
  };
}

function reposCheck(repos: readonly Repo[]): Check {
  if (repos.length === 0) {
    return {
      id: "repos",
      name: "Repos",
      level: "warning",
      result: "No repo is listed.",
      fix: "Open Set up to choose a home repo and add repos.",
    };
  }
  const missing = repos.filter((repo) => !repo.available && !repo.cloning);
  const found = repos.length - missing.length;
  if (missing.length === 0) {
    return {
      id: "repos",
      name: "Repos",
      level: "ok",
      result: `${found} listed, ${found} found on disk.`,
    };
  }
  return {
    id: "repos",
    name: "Repos",
    level: "warning",
    result: `${repos.length} listed, ${found} found on disk. Missing: ${missing.map((repo) => repo.name).join(", ")}.`,
    fix: "Clone them, or point Calin at the folder that holds them.",
  };
}

/** Who can reach Calin: the mode, and in private network mode each origin and whether Calin
 * listens on each address yet (private network spec, sections 1 and 8). */
function networkCheck(health: Health, browser: BrowserStatus | undefined): Check {
  const base = { id: "network", name: "Network" };
  const network = health.private_network;
  if (network !== null) {
    const waiting = network.listeners.filter((listener) => !listener.listening);
    const origins = network.origins.join(", ");
    if (waiting.length === 0) {
      return {
        ...base,
        level: "ok",
        result: `Private network mode: paired browsers reach Calin on ${origins}.`,
      };
    }
    return {
      ...base,
      level: "warning",
      result: `Private network mode, but Calin is not listening on ${waiting.map((listener) => listener.address).join(", ")} yet: that address is on no interface of this computer.`,
      fix: "Start the private network (Tailscale) on this computer and check its address; Calin tries again every 30 seconds.",
      command: "tailscale ip",
    };
  }
  if (browser?.public === true) {
    return { ...base, level: "ok", result: "Public mode: every browser signs in." };
  }
  return { ...base, level: "ok", result: "Local mode: Calin answers on this computer only." };
}

/** `gcloud` is optional: only a copy that is installed and signed out is a warning. */
function gcloudCheck(gcloud: GcloudStatus): Check {
  const base = { id: "gcloud", name: "Google Cloud" };
  if (!gcloud.installed) {
    return { ...base, level: "ok", result: "gcloud is not installed. It is optional." };
  }
  if (gcloud.signed_in) {
    return { ...base, level: "ok", result: `Signed in as ${gcloud.account ?? "an account"}.` };
  }
  return {
    ...base,
    level: "warning",
    result: "gcloud is installed, but not signed in.",
    fix: "Sign in from here, or on the computer where Calin runs.",
    command: "gcloud auth login",
    action: "gcloud-sign-in",
  };
}

/** The GitHub project of the settings: its title, or the reason the issues page gives too. */
function projectCheck(project: ProjectResult): Check {
  const base = { id: "projects", name: "GitHub project" };
  if (project === "checking") {
    return { ...base, level: "checking", result: "Checking…" };
  }
  if (project === "failed") {
    return { ...base, level: "unknown", result: "Couldn’t check the project." };
  }
  if (!project.configured) {
    return { ...base, level: "ok", result: "No GitHub project is set. It is optional." };
  }
  if (project.problem !== null) {
    return {
      ...base,
      level: "warning",
      result: sentenceOf(project.problem),
      fix:
        project.command === null
          ? "Check the project in Settings, Behaviour."
          : "Run this on the computer where Calin runs, then check again.",
      command: project.command ?? undefined,
    };
  }
  return {
    ...base,
    level: "ok",
    result: `Calin reads ${project.board?.title ?? project.project ?? "the project"}.`,
  };
}

/** Every check the inputs allow, then the ones that cannot run yet. */
export function doctorChecks(inputs: DoctorInputs): Check[] {
  const checks: Check[] = [];
  const { health, gcloud, runners, repos, browser, project } = inputs;
  if (health === undefined) {
    checks.push({
      id: "server",
      name: "Calin",
      level: "error",
      result: "The server does not answer.",
      fix: "Check that Calin is running, then check again.",
    });
  } else {
    checks.push({
      id: "server",
      name: "Calin",
      level: "ok",
      result: `Version ${health.version} is running${health.dry_run ? " in dry run." : "."}`,
    });
    checks.push(
      health.github_problem === null
        ? {
            id: "github",
            name: "GitHub CLI",
            level: "ok",
            result: "Logged in. Calin can read and act on GitHub.",
          }
        : {
            id: "github",
            name: "GitHub CLI",
            level: "warning",
            result: health.github_problem,
            fix: "Log in on the computer where Calin runs.",
            command: "gh auth login",
          },
    );
    checks.push(networkCheck(health, browser));
  }
  if (gcloud !== undefined) checks.push(gcloudCheck(gcloud));
  for (const runner of runners ?? []) checks.push(runnerCheck(runner, health?.dry_run === true));
  if (repos !== undefined) checks.push(reposCheck(repos));
  if (browser !== undefined) {
    checks.push(
      browser.public || browser.paired
        ? {
            id: "browser",
            name: "This browser",
            level: "ok",
            result: browser.public ? "Signed in." : "Paired with Calin.",
          }
        : {
            id: "browser",
            name: "This browser",
            level: "warning",
            result: "Not paired: it reads Calin, but cannot start tasks or change settings.",
            fix: "In a browser that is paired, open Settings, This browser, Pair another browser, and open its link here.",
          },
    );
  }
  const unsupported = "Calin does not check this yet.";
  checks.push({ id: "git", name: "git", level: "unknown", result: unsupported });
  if (project !== undefined) checks.push(projectCheck(project));
  checks.push({ id: "terminal", name: "Terminal", level: "unknown", result: unsupported });
  return checks;
}

/** How many checks need the user: warnings and errors. */
export const warningCount = (checks: readonly Check[]): number =>
  checks.filter((check) => check.level === "warning" || check.level === "error").length;

export type DoctorApi = Pick<
  Api,
  "health" | "getGcloud" | "listRunners" | "listRepos" | "getBrowser" | "getProject"
>;
export type DoctorStore = ReturnType<typeof createDoctor>;

export function createDoctor(api: DoctorApi) {
  const [checks, setChecks] = createSignal<readonly Check[] | undefined>();
  const [checkedAt, setCheckedAt] = createSignal<number | undefined>();
  const [busy, setBusy] = createSignal(false);
  let inFlight: Promise<void> | undefined;
  let projectRun = 0;
  return {
    /** `undefined` until the first run. */
    checks,
    checkedAt,
    busy,
    warnings: (): number | undefined => {
      const known = checks();
      return known === undefined ? undefined : warningCount(known);
    },
    run(): Promise<void> {
      if (inFlight !== undefined) return inFlight;
      const run = ++projectRun;
      setBusy(true);
      inFlight = Promise.all([
        api.health().catch(() => undefined),
        api.getGcloud().catch(() => undefined),
        api.listRunners().catch(() => undefined),
        api.listRepos().catch(() => undefined),
        api.getBrowser().catch(() => undefined),
      ]).then(([health, gcloud, runners, repos, browser]) => {
        const inputs = { health, gcloud, runners, repos, browser };
        setChecks(doctorChecks({ ...inputs, project: "checking" }));
        setCheckedAt(Date.now());
        setBusy(false);
        inFlight = undefined;
        void api
          .getProject()
          .catch((): ProjectResult => "failed")
          .then((project) => {
            if (run === projectRun) setChecks(doctorChecks({ ...inputs, project }));
          });
      });
      return inFlight;
    },
  };
}

const stores = new WeakMap<DoctorApi, DoctorStore>();

/** The Doctor of this API client: the status bar, the menu and the page share its answer. */
export function doctorOf(api: DoctorApi): DoctorStore {
  let store = stores.get(api);
  if (store === undefined) {
    store = createDoctor(api);
    stores.set(api, store);
  }
  return store;
}
