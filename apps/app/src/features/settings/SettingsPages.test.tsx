import type { Api } from "@calin/client/api/http";
import type { CleanupRequest } from "@calin/client/gen/CleanupRequest";
import type { RepoSettings } from "@calin/client/gen/RepoSettings";
import type { RepoSettingsSaved } from "@calin/client/gen/RepoSettingsSaved";
import type { Repo } from "@calin/client/gen/Repo";
import type { RepoProposal } from "@calin/client/gen/RepoProposal";
import { claude, claudeShown } from "../../test/runners";
import type { Settings } from "@calin/client/gen/Settings";
import {
  badRequest,
  deferred,
  makeBrowserStatus,
  makeCatalogEntry,
  makeCleanupContainer,
  makeCleanupItem,
  makeHomePull,
  makeRepo,
  makeUpdateStatus,
  mockRunnerInfo,
} from "@calin/client/testing/fixtures";
import { makeAutomation } from "@calin/client/testing/integrations";
import { flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../../test/app";
import { find, settle } from "../../test/render";
import { clickHeader, expectSortCycle } from "../../test/sorting";

const settings = (patch: Partial<Settings> = {}): Settings => ({
  home_repo: null,
  scan_roots: [],
  clone_root: null,
  max_parallel: 4,
  default_runner: null,
  default_models: {},
  default_efforts: {},
  default_permission_mode: "autonomous",
  github_refresh_minutes: 5,
  roles: [{ name: "planner", instructions: "Plan it.", description: "", hint: "" }],
  worktree_retention: undefined,
  fallback: { enabled: false, order: [] },
  ...patch,
});

const server = (patch: Partial<Api> = {}): Partial<Api> => ({
  getSettings: () => Promise.resolve(settings()),
  getBrowser: () => Promise.resolve(makeBrowserStatus()),
  listRunners: () => Promise.resolve([mockRunnerInfo]),
  listRepos: () => Promise.resolve([makeRepo("api")]),
  listWorktrees: () => Promise.resolve([]),
  homePull: () => Promise.resolve(makeHomePull()),
  pullHome: () => Promise.resolve(makeHomePull()),
  listRepoProposals: () => Promise.resolve([]),
  ...patch,
});

const button = (host: HTMLElement, name: string): HTMLButtonElement => {
  const found = [...host.querySelectorAll("button")].find(
    (one) => (one.getAttribute("aria-label") ?? one.textContent?.trim()) === name,
  );
  if (found === undefined) throw new Error(`no button ${name}`);
  return found;
};
const click = async (element: HTMLElement) => {
  element.click();
  flush();
  await settle();
};

describe("Behaviour", () => {
  const interval = (host: HTMLElement) =>
    find<HTMLInputElement>(host, '[aria-label="Minutes between looks for a new version"]');

  it.each([
    ["40", 40],
    ["0", 0],
    ["5000", 1440],
  ])("saves %s typed as the minutes between looks for a new version", async (typed, saved) => {
    const putSettings = vi.fn((body: Settings) => Promise.resolve(body));
    const { host } = await mountApp("/settings/behaviour", { api: server({ putSettings }) });
    await until(() => host.textContent?.includes("Look for a new version") === true);
    expect(interval(host).value).toBe("15");
    interval(host).value = typed;
    interval(host).dispatchEvent(new Event("input", { bubbles: true }));
    flush();
    await click(button(host, "Save"));
    expect(putSettings.mock.calls[0]?.[0].update_check_minutes).toBe(saved);
  });

  it("shows the interval that was saved", async () => {
    const getSettings = () => Promise.resolve(settings({ update_check_minutes: 90 }));
    const { host } = await mountApp("/settings/behaviour", { api: server({ getSettings }) });
    await until(() => host.textContent?.includes("Look for a new version") === true);
    expect(interval(host).value).toBe("90");
  });

  it("says when the last check ran and why it failed, and checks now", async () => {
    const failed = makeUpdateStatus({
      checked_at: Date.now() - 5 * 60_000,
      check_error: "GitHub answered 503",
    });
    const checkForUpdate = vi.fn(() =>
      Promise.resolve(makeUpdateStatus({ checked_at: Date.now() })),
    );
    const { host } = await mountApp("/settings/behaviour", {
      api: server({ getUpdate: () => Promise.resolve(failed), checkForUpdate }),
    });
    await until(() => host.textContent?.includes("Last checked 5 min ago.") === true);
    expect(host.textContent).toContain("The last check failed: GitHub answered 503");
    await click(button(host, "Check now"));
    expect(checkForUpdate).toHaveBeenCalledOnce();
    await until(() => host.textContent?.includes("Last checked just now.") === true);
    expect(host.textContent).toContain("Version 1.0.0 is the latest.");
    expect(host.textContent).not.toContain("The last check failed");
  });

  it("says why instead when this Calin never looks", async () => {
    const { host } = await mountApp("/settings/behaviour", { api: server() });
    await until(() => host.textContent?.includes("Look for a new version") === true);
    expect(host.textContent).toContain("it is a build of your own (dev), not a release");
    expect(host.textContent).not.toContain("Check now");
  });

  it("saves independent task defaults", async () => {
    const putSettings = vi.fn((body: Settings) => Promise.resolve(body));
    const { host } = await mountApp("/settings/behaviour", { api: server({ putSettings }) });
    await until(() => host.textContent?.includes("Default permissions") === true);
    await click(button(host, "Ask every time"));
    await click(button(host, "On"));
    await click(button(host, "Save"));
    expect(putSettings.mock.calls[0]?.[0].task_preferences).toEqual({
      idle_handoff: "ask",
      check_output: true,
    });
  });

  it("saves the permission mode that was chosen, and says it was saved", async () => {
    const putSettings = vi.fn((body: Settings) => Promise.resolve(body));
    const { host } = await mountApp("/settings/behaviour", { api: server({ putSettings }) });
    await until(() => host.textContent?.includes("Default permissions") === true);
    expect(button(host, "Save").disabled).toBe(true);
    await click(button(host, "Ask"));
    expect(button(host, "Ask").getAttribute("aria-pressed")).toBe("true");
    expect(button(host, "Save").disabled).toBe(false);
    await click(button(host, "Save"));
    expect(putSettings).toHaveBeenCalledOnce();
    expect(putSettings.mock.calls[0]?.[0].default_permission_mode).toBe("ask");
    expect(find(host, '[role="status"]').textContent).toBe("Saved.");
  });

  it("shows why the server refused, and keeps the edit", async () => {
    const putSettings = () => Promise.reject(badRequest("max_parallel must be at least 1"));
    const { host } = await mountApp("/settings/behaviour", { api: server({ putSettings }) });
    await until(() => host.textContent?.includes("Default permissions") === true);
    await click(button(host, "Ask"));
    await click(button(host, "Save"));
    expect(find(host, '[role="alert"]').textContent).toBe(
      "Not saved: max_parallel must be at least 1",
    );
    expect(button(host, "Ask").getAttribute("aria-pressed")).toBe("true");
  });

  describe("the GitHub project", () => {
    const view = (patch: Partial<Awaited<ReturnType<Api["getProject"]>>>) => ({
      configured: true,
      project: "acme/1",
      board: null,
      problem: null,
      command: null,
      ...patch,
    });
    const shown = async (
      project: Awaited<ReturnType<Api["getProject"]>>,
      named: string | undefined = "acme/1",
    ) => {
      const api = server({
        getSettings: () => Promise.resolve(settings({ github_project: named })),
        getProject: () => Promise.resolve(project),
      });
      const { host } = await mountApp("/settings/behaviour", { api });
      await until(() => host.textContent?.includes("GitHub project") === true);
      return host;
    };

    const openDoctor = async (getProject: Api["getProject"]) => {
      const { host } = await mountApp("/settings/doctor", { api: server({ getProject }) });
      await until(() => host.textContent?.includes("GitHub project") === true);
      return host;
    };

    it("shows Checking… only while Doctor is waiting for the project", async () => {
      const request = deferred<ReturnType<typeof view>>();
      const host = await openDoctor(() => request.promise);
      expect(host.textContent).toMatch(/GitHub project\s*Checking…/);
      request.reject(new Error("offline"));
      await until(() => host.textContent?.includes("Couldn’t check the project.") === true);
      expect(host.textContent).not.toContain("Checking…");
    });

    it("keeps the latest Doctor result when an older project read finishes last", async () => {
      const first = deferred<ReturnType<typeof view>>();
      const retry = deferred<ReturnType<typeof view>>();
      let request = first;
      const host = await openDoctor(() => request.promise);
      request = retry;
      await click(button(host, "Check again"));
      retry.resolve(view({ configured: false, project: null }));
      await until(() => host.textContent?.includes("No GitHub project is set.") === true);
      first.resolve(view({ problem: "the project was not found" }));
      await settle();
      expect(host.textContent).toContain("No GitHub project is set.");
    });

    it("names the project it can read", async () => {
      const board = { title: "SPRINTS", url: "https://example.test", statuses: [], items: [] };
      const host = await shown(view({ board }));
      await until(() => host.textContent?.includes("Saved project: SPRINTS") === true);
    });

    it("says why it cannot, with the command and a way to copy it, and no alert", async () => {
      const host = await shown(
        view({
          problem: "the GitHub token cannot read projects",
          command: "gh auth refresh -s read:project",
        }),
      );
      await until(
        () => host.textContent?.includes("The GitHub token cannot read projects.") === true,
      );
      expect(find(host, "code").textContent).toBe("gh auth refresh -s read:project");
      expect(button(host, "Copy command")).toBeDefined();
      expect(host.querySelector('[role="alert"]')).toBeNull();
    });

    it("says nothing when no project is named", async () => {
      const host = await shown(view({ configured: false, project: null }), undefined);
      await settle();
      expect(host.textContent).not.toContain("Saved project");
      expect(host.textContent).not.toContain("Reading the project");
    });
  });

  it("says a browser that is not paired cannot change settings, and disables Save", async () => {
    const api = server({
      getBrowser: () => Promise.resolve(makeBrowserStatus({ paired: false })),
    });
    const { host } = await mountApp("/settings/behaviour", { api });
    await until(() => host.textContent?.includes("not paired") === true);
    await click(button(host, "Ask"));
    expect(button(host, "Save").disabled).toBe(true);
  });
});

describe("Worktrees", () => {
  it("says 0 is no limit and that nothing reclaims worktrees yet", async () => {
    const { host } = await mountApp("/settings/worktrees", { api: server() });
    await until(() => host.textContent?.includes("no limit") === true);
    expect(host.textContent).toContain("does not reclaim any worktree");
    expect(host.textContent).toContain("worktrees (no limit)");
  });

  it("cleans up what no active task uses, says what was skipped and what was refused, and reads the list again", async () => {
    const listWorktrees = vi.fn(() => Promise.resolve([]));
    const cleanupPlan = vi.fn(() =>
      Promise.resolve({
        items: [makeCleanupItem({ remote_tip: "b".repeat(40) })],
        skipped: [
          {
            session_id: "s2",
            session_title: "Still at work",
            session_repo_id: "r2",
            repo_name: "web",
            branch: "calin/web-def456",
            reason: "its task is not archived",
          },
        ],
        all_merged: false,
      }),
    );
    const cleanUp = vi.fn((body: CleanupRequest) =>
      Promise.resolve({
        items: body.items.map((item) => ({
          ...item,
          worktree_removed: true,
          local_deleted: true,
          remote_deleted: false,
          refused: "deleted on this machine; origin kept it: protected branch",
        })),
      }),
    );
    const { host } = await mountApp("/settings/worktrees", {
      api: server({ listWorktrees, cleanupPlan, cleanUp }),
    });
    await until(() => host.textContent?.includes("Worktrees on disk") === true);
    await click(button(host, "Clean up"));
    await until(() => document.body.querySelector('[role="dialog"]') !== null);
    expect(cleanupPlan).toHaveBeenCalledWith();
    const dialog = find(document.body, '[role="dialog"]');
    expect(dialog.getAttribute("aria-label")).toBe("Clean up 1 worktree and 1 branch?");
    expect(dialog.textContent).toContain(
      "Deletes the branch calin/fix-abc123 on this machine and on origin",
    );
    expect(find(dialog, "details").textContent).toContain(
      "Still at work): its task is not archived",
    );
    const reads = listWorktrees.mock.calls.length;
    await click(button(dialog, "Clean up"));
    await until(() => listWorktrees.mock.calls.length === reads + 1);
    expect(cleanUp.mock.calls[0]?.[0].scope).toEqual({ scope: "unused" });
    expect(cleanUp.mock.calls[0]?.[0].discard_unsaved).toBe(false);
    expect(cleanUp.mock.calls[0]?.[0].items[0]?.remote_tip).toBe("b".repeat(40));
    const done = find(document.body, '[role="dialog"]');
    expect(done.textContent).toContain("origin kept it: protected branch");
    expect(listWorktrees.mock.calls.length).toBe(reads + 1);
  });

  it("removes the containers ticked, though no worktree is left, and says what became of them", async () => {
    const containers = [
      makeCleanupContainer(),
      makeCleanupContainer({ id: "d".repeat(64), name: "cache" }),
      makeCleanupContainer({ id: "e".repeat(64), name: "queue" }),
    ];
    const cleanUp = vi.fn((_body: CleanupRequest) =>
      Promise.resolve({
        items: [],
        containers: [{ id: "c".repeat(64) }, { id: "d".repeat(64), refused: "podman: busy" }],
      }),
    );
    const { host } = await mountApp("/settings/worktrees", {
      api: server({
        cleanupPlan: () =>
          Promise.resolve({ items: [], skipped: [], all_merged: false, containers }),
        cleanUp,
      }),
    });
    await until(() => host.textContent?.includes("Worktrees on disk") === true);
    await click(button(host, "Clean up"));
    const dialog = () => find(document.body, '[role="dialog"]');
    expect(dialog().getAttribute("aria-label")).toBe("Choose what to clean up");
    const boxes = [...dialog().querySelectorAll<HTMLInputElement>('input[type="checkbox"]')];
    expect(boxes.map((box) => box.checked)).toEqual([false, false, false]);
    expect(button(dialog(), "Clean up").disabled).toBe(true);
    await click(boxes[0] as HTMLInputElement);
    await click(boxes[1] as HTMLInputElement);
    expect(dialog().getAttribute("aria-label")).toBe("Clean up 2 containers?");
    await click(button(dialog(), "Clean up"));
    await until(() => dialog().getAttribute("aria-label") === "Clean-up done");
    expect(cleanUp.mock.calls[0]?.[0].containers?.map((one) => one.id)).toEqual([
      "c".repeat(64),
      "d".repeat(64),
    ]);
    expect(dialog().textContent).toContain("Container removed");
    expect(dialog().textContent).toContain("Container not removed: podman: busy");
    expect(dialog().textContent).not.toContain("Nothing was cleaned up");
  });

  it("previews one batch and submits only the selected items with their exact risks", async () => {
    const items = [
      makeCleanupItem(),
      makeCleanupItem({ session_repo_id: "files", uncommitted: 1 }),
      makeCleanupItem({ session_repo_id: "commits", unsaved_commits: 1 }),
      makeCleanupItem({ session_repo_id: "both", uncommitted: 2, unsaved_commits: 3 }),
    ];
    const cleanUp = vi.fn((_body: CleanupRequest) => Promise.resolve({ items: [] }));
    const { host } = await mountApp("/settings/worktrees", {
      api: server({
        cleanupPlan: () => Promise.resolve({ items, skipped: [], all_merged: false }),
        cleanUp,
      }),
    });
    await until(() => host.textContent?.includes("Worktrees on disk") === true);
    await click(button(host, "Clean up"));
    const dialog = find(document.body, '[role="dialog"]');
    const toggle = (words: string) => {
      const label = [...dialog.querySelectorAll("label")].find((one) =>
        one.textContent?.includes(words),
      );
      if (!label) throw new Error(`Missing choice for ${words}`);
      return find<HTMLInputElement>(label, "input");
    };
    const files = toggle("uncommitted files");
    const commits = toggle("unpushed commits");
    expect(files.checked).toBe(false);
    expect(commits.checked).toBe(false);
    expect(dialog.textContent).toContain("1 worktree and 1 branch");
    expect(dialog.textContent).toContain("2 uncommitted files and 3 unpushed commits");
    const rows = dialog.querySelectorAll("li");
    expect(rows[1]?.textContent).toContain("Excluded");
    await click(commits);
    expect(rows[2]?.textContent).toContain("Deletes the worktree");
    expect(rows[3]?.textContent).toContain("Excluded");
    await click(files);
    expect(dialog.textContent).toContain("4 worktrees and 4 branches");
    expect(rows[3]?.textContent).toContain("Deletes the worktree");
    await click(commits);
    expect(rows[3]?.textContent).toContain("Excluded");
    expect(dialog.textContent).toContain("2 worktrees and 2 branches");
    expect(cleanUp).not.toHaveBeenCalled();
    await click(button(dialog, "Clean up"));
    expect(cleanUp).toHaveBeenCalledOnce();
    expect(cleanUp.mock.calls[0]?.[0]).toMatchObject({
      scope: { scope: "unused" },
      discard_unsaved: true,
      items: [
        { session_repo_id: "r1", uncommitted: 0, unsaved_commits: 0 },
        { session_repo_id: "files", uncommitted: 1, unsaved_commits: 0 },
      ],
    });
  });
});

describe("Agents", () => {
  it("says a role with no runner and no effort uses the task's own, never 'null'", async () => {
    const api = server({ getSettings: () => Promise.resolve(settings()) });
    const { host } = await mountApp("/settings/agents", { api });
    await until(() => host.textContent?.includes("planner") === true);
    expect(host.textContent).toContain("The task's own runner");
    expect(host.textContent).not.toContain("null");
  });

  it("edits a role's instructions and keeps them in the saved settings", async () => {
    const putSettings = vi.fn((body: Settings) => Promise.resolve(body));
    const { host } = await mountApp("/settings/agents", { api: server({ putSettings }) });
    await until(() => host.textContent?.includes("Plan it.") === true);
    await click(button(host, "Edit"));
    const area = find<HTMLTextAreaElement>(host, 'textarea[aria-label="Instructions of planner"]');
    area.value = "Plan it well.";
    area.dispatchEvent(new Event("input", { bubbles: true }));
    flush();
    await click(button(host, "Save"));
    expect(putSettings.mock.calls[0]?.[0].roles?.[0]?.instructions).toBe("Plan it well.");
  });

  it("lists every agent, skill and slash command with its description", async () => {
    const listCatalog = () =>
      Promise.resolve([
        makeCatalogEntry("agent", "reviewer", "Reads a diff."),
        makeCatalogEntry("skill", "archify", "Draws diagrams.", "project"),
        makeCatalogEntry("command", "tools:go", "", "plugin"),
      ]);
    const { host } = await mountApp("/settings/agents", { api: server({ listCatalog }) });
    await until(() => host.textContent?.includes("Draws diagrams.") === true);
    const card = find(host, '[aria-label="Agents and skills"]');
    for (const text of ["Agents", "Skills", "Slash commands", "reviewer", "Reads a diff."]) {
      expect(card.textContent).toContain(text);
    }
    expect(card.textContent).toContain("/archify");
    expect(card.textContent).toContain("Home repo");
    expect(card.textContent).toContain("/tools:go");
    expect(card.textContent).toContain("Plugin");
  });

  describe("with a runner catalog", () => {
    const GROUP = '[role="group"][aria-label="Default model for Claude Code"]';
    const models = (host: HTMLElement) =>
      [...find(host, GROUP).querySelectorAll("[aria-pressed]")].map((one) => one.textContent);

    it("keeps a folded saved default in view and saves one picked from the fold", async () => {
      const putSettings = vi.fn((body: Settings) => Promise.resolve(body));
      const { host } = await mountApp("/settings/agents", {
        api: server({
          listRunners: () => Promise.resolve([claude]),
          getSettings: () =>
            Promise.resolve(settings({ default_models: { claude: "claude-opus-4-8" } })),
          putSettings,
        }),
      });
      await until(() => host.querySelector(GROUP) !== null);
      expect(models(host)).toEqual(["CLI default", ...claudeShown, "Opus 4.8"]);
      expect(button(host, "Opus 4.8").getAttribute("aria-pressed")).toBe("true");
      await click(button(host, "1 more"));
      await click(button(host, "claude-opus-5-6"));
      await click(button(host, "Save"));
      expect(putSettings.mock.calls[0]?.[0].default_models).toEqual({ claude: "claude-opus-5-6" });
    });

    it("offers every fallback agent in the order of the model choices, with no fold", async () => {
      const { host } = await mountApp("/settings/agents", {
        api: server({ listRunners: () => Promise.resolve([claude]) }),
      });
      await until(() => host.textContent?.includes("Add an agent") === true);
      const offered = [...host.querySelectorAll("button")]
        .map((one) => one.textContent ?? "")
        .filter((label) => label.startsWith("+ Claude Code"));
      expect(offered).toEqual([
        "+ Claude Code",
        "+ Claude Code · opus",
        "+ Claude Code · nova",
        "+ Claude Code · claude-opus-5-6",
        "+ Claude Code · claude-opus-4-8",
      ]);
    });
  });

  it("says so when Claude Code has nothing, and offers no agent to a role", async () => {
    const { host } = await mountApp("/settings/agents", { api: server() });
    await until(() => host.textContent?.includes("None found") === true);
    await click(button(host, "Edit"));
    expect(host.querySelector('[aria-label="Agent of planner"]')).toBeNull();
  });

  it("picks an agent for a role, saves it, and saves none when it is cleared", async () => {
    const listCatalog = () =>
      Promise.resolve([
        makeCatalogEntry("agent", "reviewer", "Reads a diff."),
        makeCatalogEntry("agent", "toolsmith"),
      ]);
    const putSettings = vi.fn((body: Settings) => Promise.resolve(body));
    const { host } = await mountApp("/settings/agents", {
      api: server({ listCatalog, putSettings }),
    });
    await until(() => host.textContent?.includes("Plan it.") === true);
    await click(button(host, "Edit"));
    await click(button(find(host, '[aria-label="Agent of planner"]'), "reviewer"));
    expect(host.textContent).toContain("agent reviewer");
    await click(button(host, "Save"));
    expect(putSettings.mock.calls[0]?.[0].roles?.[0]?.agent).toBe("reviewer");

    await click(button(find(host, '[aria-label="Agent of planner"]'), "None"));
    await click(button(host, "Save"));
    expect(putSettings.mock.calls[1]?.[0].roles?.[0]?.agent).toBeUndefined();
  });

  const input = async (host: HTMLElement, selector: string, value: string) => {
    const field = find<HTMLInputElement | HTMLTextAreaElement>(host, selector);
    field.value = value;
    field.dispatchEvent(new Event("input", { bubbles: true }));
    flush();
    await settle();
  };

  it("edits when to dispatch a role, its hint and whether it may dispatch, and saves them", async () => {
    const putSettings = vi.fn((body: Settings) => Promise.resolve(body));
    const { host } = await mountApp("/settings/agents", { api: server({ putSettings }) });
    await until(() => host.textContent?.includes("Plan it.") === true);
    await click(button(host, "Edit"));
    await input(host, 'input[aria-label="When to dispatch planner"]', "Leads a task.");
    await input(host, 'input[aria-label="Model and effort hint of planner"]', "Strong model.");
    await click(button(find(host, '[aria-label="planner may dispatch"]'), "Yes"));
    expect(host.textContent).toContain("Leads a task.");
    await click(button(host, "Save"));
    const saved = putSettings.mock.calls[0]?.[0].roles?.[0];
    expect(saved).toMatchObject({
      description: "Leads a task.",
      hint: "Strong model.",
      can_dispatch: true,
    });
  });

  it("shows what a saved role is told, as a lead and as a child", async () => {
    const readRolePrompt = vi.fn((name: string, as: "lead" | "child") =>
      Promise.resolve({ text: `# Calin for ${name} as ${as}` }),
    );
    const { host } = await mountApp("/settings/agents", { api: server({ readRolePrompt }) });
    await until(() => host.textContent?.includes("Plan it.") === true);
    await click(button(host, "Edit"));
    await click(button(host, "What planner is told"));
    await until(() => host.textContent?.includes("# Calin for planner as lead") === true);
    await click(button(find(host, '[aria-label="Told as"]'), "A child"));
    await until(() => host.textContent?.includes("# Calin for planner as child") === true);
    expect(readRolePrompt.mock.calls).toEqual([
      ["planner", "lead"],
      ["planner", "child"],
    ]);
  });

  it("restores the default roles that are missing and resets one role to its default", async () => {
    const defaults = [
      { name: "planner", instructions: "Lead well.", description: "Leads.", hint: "Strong." },
      { name: "explorer", instructions: "Look.", description: "Finds code.", hint: "Fast." },
    ];
    const listDefaultRoles = () => Promise.resolve(defaults);
    const putSettings = vi.fn((body: Settings) => Promise.resolve(body));
    const { host } = await mountApp("/settings/agents", {
      api: server({ listDefaultRoles, putSettings }),
    });
    await until(() => host.textContent?.includes("Plan it.") === true);
    await click(button(host, "Add the missing default roles"));
    expect(host.textContent).toContain("explorer");
    // The planner the user edited is kept until they reset it.
    expect(host.textContent).toContain("Plan it.");
    await click(button(host, "Edit"));
    await click(button(host, "Reset planner to its default"));
    await click(button(host, "Save"));
    const roles = putSettings.mock.calls[0]?.[0].roles ?? [];
    expect(roles.map((role) => [role.name, role.instructions])).toEqual([
      ["planner", "Lead well."],
      ["explorer", "Look."],
    ]);
  });

  it("sets the lead role of new tasks and how many children run and how deep", async () => {
    const putSettings = vi.fn((body: Settings) => Promise.resolve(body));
    const getSettings = () =>
      Promise.resolve(
        settings({
          roles: [
            { name: "planner", instructions: "Plan it.", description: "", hint: "" },
            { name: "boss", instructions: "Run it.", description: "", hint: "" },
          ],
          lead_role: "planner",
          max_children: 4,
          max_depth: 3,
        }),
      );
    const { host } = await mountApp("/settings/agents", {
      api: server({ getSettings, putSettings }),
    });
    await until(() => host.textContent?.includes("Run it.") === true);
    await click(button(find(host, '[aria-label="Lead role of new tasks"]'), "boss"));
    await input(host, 'input[aria-label="Children running at once"]', "6");
    await input(host, 'input[aria-label="Levels of children"]', "2");
    await input(host, 'input[aria-label="Suggest compaction above"]', "38");
    await click(button(host, "Save"));
    expect(putSettings.mock.calls[0]?.[0]).toMatchObject({
      lead_role: "boss",
      max_children: 6,
      max_depth: 2,
      compaction_threshold_percent: 38,
    });
  });

  it("marks the agent of a role that Claude Code no longer lists", async () => {
    const getSettings = () =>
      Promise.resolve(
        settings({
          roles: [
            { name: "planner", instructions: "Plan it.", description: "", hint: "", agent: "gone" },
          ],
        }),
      );
    const listCatalog = () => Promise.resolve([makeCatalogEntry("agent", "reviewer")]);
    const { host } = await mountApp("/settings/agents", {
      api: server({ getSettings, listCatalog }),
    });
    await until(() => host.textContent?.includes("agent gone") === true);
    await click(button(host, "Edit"));
    const group = find(host, '[aria-label="Agent of planner"]');
    expect(button(group, "gone (not found)").getAttribute("aria-pressed")).toBe("true");
  });
});

describe("Connectors", () => {
  it("is honest: not available yet, no rows", async () => {
    const { host } = await mountApp("/settings/connectors", { api: server() });
    expect(host.textContent).toContain("Not available yet");
    expect(host.querySelector('[role="row"]')).toBeNull();
  });
});

describe("the settings menu", () => {
  it("is the page on a phone, in three groups", async () => {
    const { host } = await mountApp("/settings", { api: server(), width: PHONE });
    const main = find(host, "main");
    for (const title of ["Work", "This machine", "Interface"]) {
      expect(main.querySelector(`section[aria-label="${title}"]`)).not.toBeNull();
    }
    expect(main.textContent).toContain("Doctor");
  });

  it("opens Behaviour on a desk and shows Doctor's warnings next to its name", async () => {
    const { host } = await mountApp("/settings", {
      api: server({ listRepos: () => Promise.resolve([]) }),
    });
    await until(() => host.textContent?.includes("1 warning") === true);
    expect(find(host, "main").textContent).toContain("Default permissions");
    expect(
      find(host, 'nav[aria-label="Settings"] a[href="/settings/doctor"]').textContent,
    ).toContain("1 warning");
  });
});

describe("Scheduled tasks", () => {
  const nightly = makeAutomation("a1", { name: "Nightly deps" });
  const weekly = makeAutomation("a2", { name: "Weekly report" });
  const deleteButton = (host: HTMLElement, name: string) =>
    find<HTMLButtonElement>(host, `[aria-label="Delete ${name}"]`);

  it.each([
    ["desk", undefined],
    ["phone", PHONE],
  ])("deletes one after a confirmation; its row leaves the list (%s)", async (_, width) => {
    let listed = [nightly, weekly];
    const deleteAutomation = vi.fn((id: string) => {
      listed = listed.filter((one) => one.id !== id);
      return Promise.resolve();
    });
    const { host, data } = await mountApp("/settings/scheduled", {
      width,
      api: server({ listAutomations: () => Promise.resolve(listed), deleteAutomation }),
    });
    await until(() => host.textContent?.includes("Nightly deps") === true);
    await click(deleteButton(host, "Nightly deps"));
    const dialog = find(document.body, '[role="dialog"]');
    expect(dialog.getAttribute("aria-label")).toBe("Delete “Nightly deps”?");
    expect(deleteAutomation).not.toHaveBeenCalled();
    await click(button(dialog as HTMLElement, "Delete the scheduled task"));
    await until(() => document.querySelector('[role="dialog"]') === null);
    expect(deleteAutomation).toHaveBeenCalledWith("a1");
    await until(() => host.textContent?.includes("Nightly deps") === false);
    expect(host.textContent).toContain("Weekly report");
    expect(data.scheduled()).toBe(1);
  });

  it("keeps the row and says why the server refused", async () => {
    const { host } = await mountApp("/settings/scheduled", {
      api: server({
        listAutomations: () => Promise.resolve([nightly]),
        deleteAutomation: () => Promise.reject(new Error("unknown automation a1")),
      }),
    });
    await until(() => host.textContent?.includes("Nightly deps") === true);
    await click(deleteButton(host, "Nightly deps"));
    await click(button(find(document.body, '[role="dialog"]'), "Delete the scheduled task"));
    await until(() => document.querySelector('[role="dialog"] [role="alert"]') !== null);
    expect(find(document.body, '[role="dialog"] [role="alert"]').textContent).toBe(
      "Not deleted: unknown automation a1",
    );
    expect(host.textContent).toContain("Nightly deps");
  });
});

describe("Projects and repos", () => {
  it("adds a repo from a typed path and lists it afterwards", async () => {
    let repos = [makeRepo("api")];
    const listFolders = vi.fn((path?: string) =>
      Promise.resolve({
        path: path ?? "/home/me",
        parent: "/home/me/code",
        home: "/home/me",
        git: path === "/home/me/code/web",
        folders: [],
        truncated: false,
      }),
    );
    const scanFolder = vi.fn(() =>
      Promise.resolve({
        path: "/home/me/code",
        repos: [
          { name: "api", path: "/home/me/code/api", url: null, declared: true },
          { name: "web", path: "/home/me/code/web", url: null, declared: false },
        ],
        notes: [],
      }),
    );
    const addRepos = vi.fn(() => {
      repos = [...repos, makeRepo("web")];
      return Promise.resolve({
        added: ["web"],
        status: { home_repo: "/home/me/home", repos_file_uncommitted: false },
      });
    });
    const { host } = await mountApp("/settings/projects", {
      api: server({
        getSettings: () => Promise.resolve(settings({ home_repo: "/home/me/home" })),
        listRepos: () => Promise.resolve(repos),
        homeStatus: () => Promise.resolve({ home_repo: null, repos_file_uncommitted: false }),
        listFolders,
        scanFolder,
        addRepos,
      }),
    });
    await until(() => button(host, "Scan a folder").disabled === false);
    await click(button(host, "Scan a folder"));
    await until(() => host.querySelector('[aria-label="Go to a path"]') !== null);
    const input = find<HTMLInputElement>(host, '[aria-label="Go to a path"]');
    input.value = "/home/me/code/web";
    input.dispatchEvent(new InputEvent("input", { bubbles: true }));
    await settle();
    await click(button(host, "Go"));
    await until(() => listFolders.mock.calls.some(([path]) => path === "/home/me/code/web"));
    await click(button(host, "Scan this folder"));
    // A git repo is added alone: its parent is scanned and only the repo is ticked.
    await until(() => scanFolder.mock.calls.length === 1);
    expect(scanFolder).toHaveBeenCalledWith("/home/me/code");
    await until(() => button(host, "Add 1 repo") !== undefined);
    await click(button(host, "Add 1 repo"));
    expect(addRepos).toHaveBeenCalledWith({
      folder: "/home/me/code",
      paths: ["/home/me/code/web"],
    });
    await until(() => host.textContent?.includes("/code/web") === true);
  });
});

const pickBranch = async (host: HTMLElement, label: string, branch: string) => {
  const select = find<HTMLSelectElement>(host, `select[aria-label="${label}"]`);
  select.value = branch;
  select.dispatchEvent(new Event("change", { bubbles: true }));
  await settle();
};

const type = async (host: HTMLElement, label: string, text: string) => {
  const input = find<HTMLInputElement>(host, `[aria-label="${label}"]`);
  input.value = text;
  input.dispatchEvent(new InputEvent("input", { bubbles: true }));
  await settle();
};

describe("a declared repo in Projects", () => {
  it("edits branches and commands in one save, accepts a proposal, and offers to commit repos.yaml", async () => {
    let repos = [makeRepo("api", { declared: true, setup: "cargo fetch" })];
    const uncommitted = { home_repo: "/home/me/home", repos_file_uncommitted: true };
    const setRepoSettings = vi.fn((_id: string, body: RepoSettings) => {
      const declared_default_branch = body.default_branch;
      repos = [makeRepo("api", { declared: true, ...body, declared_default_branch })];
      return Promise.resolve({ repos, status: uncommitted });
    });
    const proposal: RepoProposal = {
      id: "p1",
      repo_id: "api",
      repo_name: "api",
      key: "checks",
      value: ["cargo test"],
      reason: "tests were added",
      session_id: "s1",
      proposed_at: 1,
    };
    const acceptRepoProposal = vi.fn(() => {
      repos = [makeRepo("api", { ...repos[0], checks: ["cargo test"] })];
      return Promise.resolve({ repos, status: uncommitted });
    });
    const { host } = await mountApp("/settings/projects", {
      api: server({
        getSettings: () => Promise.resolve(settings({ home_repo: "/home/me/home" })),
        listRepos: () => Promise.resolve(repos),
        homeStatus: () => Promise.resolve({ ...uncommitted, repos_file_uncommitted: false }),
        listRepoProposals: () => Promise.resolve([proposal]),
        listRepoBranches: () => Promise.resolve(["dev", "main"]),
        setRepoSettings,
        acceptRepoProposal,
      }),
    });
    await until(() => host.textContent?.includes("tests were added") === true);
    expect(host.textContent).not.toContain("uncommitted changes");

    await click(button(host, "Edit api"));
    await until(() => host.querySelectorAll("select option").length > 6);
    await pickBranch(host, "Default branch of api", "dev");
    await pickBranch(host, "Test environment of api", "dev");
    await pickBranch(host, "Production of api", "main");
    await type(host, "Clean of api", "rm -rf target");
    await click(button(host, "Save repo"));
    expect(setRepoSettings).toHaveBeenCalledExactlyOnceWith("api", {
      default_branch: "dev",
      dev_branch: "dev",
      prod_branch: "main",
      clean: "rm -rf target",
    });
    await until(() => host.textContent?.includes("uncommitted changes") === true);
    expect(host.querySelector('[aria-label="Clean of api"]')).toBeNull();
    expect(host.textContent).toContain("test dev");
    expect(host.textContent).toContain("prod main");

    await click(button(host, "Accept"));
    expect(acceptRepoProposal).toHaveBeenCalledWith("p1");
    await until(() => host.textContent?.includes("tests were added") === false);
    expect(host.textContent).toContain("cargo test");
  });
});

describe("a repo's branches in Projects", () => {
  const DEFAULT = 'select[aria-label="Default branch of api"]';
  const picker = (host: HTMLElement) => find<HTMLSelectElement>(host, DEFAULT);
  const open = async (patch: Partial<Api>, width?: number) => {
    const { host } = await mountApp("/settings/projects", {
      // Not declared in repos.yaml: its default branch can be changed all the same.
      api: server({
        listRepos: () => Promise.resolve([makeRepo("api", { default_branch: "main" })]),
        listRepoBranches: () => Promise.resolve(["dev", "main"]),
        ...patch,
      }),
      ...(width === undefined ? {} : { width }),
    });
    await until(() => host.querySelector('[aria-label="Edit api"]') !== null);
    await click(button(host, "Edit api"));
    await until(() => !picker(host).disabled || host.querySelector('[role="alert"]') !== null);
    return host;
  };
  const moved = (branch: string) => [makeRepo("api", { default_branch: branch })];
  const pick = (host: HTMLElement, branch: string) =>
    pickBranch(host, "Default branch of api", branch);
  const shows = (host: HTMLElement, name: string) =>
    [...host.querySelectorAll("button")].some((one) => one.textContent?.trim() === name);

  it("saves the default branch of a repo not in repos.yaml, and offers nothing else", async () => {
    const setDefaultBranch = vi.fn((_id: string, branch: string) => Promise.resolve(moved(branch)));
    const host = await open({ setDefaultBranch });
    expect(picker(host).value).toBe("main");
    expect(host.textContent).toContain("Calin's clone, not GitHub");
    expect(host.querySelectorAll('select[aria-label$=" of api"]')).toHaveLength(1);
    expect(host.querySelector('[aria-label="Clean of api"]')).toBeNull();
    await pick(host, "dev");
    await click(button(host, "Save repo"));
    expect(setDefaultBranch).toHaveBeenCalledWith("api", "dev");
    await until(() => host.textContent?.includes("The default branch of api is dev.") === true);
    expect(host.querySelector(DEFAULT)).toBeNull();
  });

  it("is busy while GitHub is asked, on a phone too, then shows the branch it has", async () => {
    const answer = deferred<ReturnType<typeof moved>>();
    const refreshDefaultBranch = vi.fn(() => answer.promise);
    const host = await open({ refreshDefaultBranch }, PHONE);
    await click(button(host, "Refresh from GitHub"));
    expect(button(host, "Asking GitHub…").disabled).toBe(true);
    expect(button(host, "Save repo").disabled).toBe(true);
    answer.resolve(moved("next"));
    await until(() => host.textContent?.includes("The default branch of api is next.") === true);
    expect(host.querySelector(DEFAULT)).toBeNull();
    expect(refreshDefaultBranch).toHaveBeenCalledExactlyOnceWith("api");
  });

  it("keeps the choice and says why the server refused", async () => {
    const host = await open({
      setDefaultBranch: () => Promise.reject(badRequest("dev is gone")),
    });
    await pick(host, "dev");
    await click(button(host, "Save repo"));
    await until(() => host.querySelector('[role="alert"]') !== null);
    expect(find(host, '[role="alert"]').textContent).toContain("dev is gone");
    expect(picker(host).value).toBe("dev");
    expect(button(host, "Save repo").disabled).toBe(false);
  });

  it("offers the refresh only while repos.yaml does not declare the default branch", async () => {
    const declared = { declared: true, default_branch: "dev" };
    const host = await open({
      listRepos: () =>
        Promise.resolve([makeRepo("api", { ...declared, declared_default_branch: "dev" })]),
    });
    expect(picker(host).value).toBe("dev");
    expect(shows(host, "Refresh from GitHub")).toBe(false);
    const other = await open({ listRepos: () => Promise.resolve([makeRepo("api", declared)]) });
    expect(picker(other).value).toBe("");
    expect(picker(other).selectedOptions[0]?.textContent).toBe("Not set");
    expect(shows(other, "Refresh from GitHub")).toBe(true);
  });

  it("keeps the commands typed in a declared repo when its default branch is refreshed", async () => {
    const repo = (branch: string) => [makeRepo("api", { declared: true, default_branch: branch })];
    const host = await open({
      listRepos: () => Promise.resolve(repo("main")),
      refreshDefaultBranch: () => Promise.resolve(repo("next")),
    });
    await type(host, "Clean of api", "make clean");
    await click(button(host, "Refresh from GitHub"));
    await until(() => host.textContent?.includes("The default branch of api is next.") === true);
    expect(find<HTMLInputElement>(host, '[aria-label="Clean of api"]').value).toBe("make clean");
    expect(picker(host).value).toBe("");
  });

  it("shows the branches of a repo with no clone and still saves its commands", async () => {
    const repo = makeRepo("api", {
      declared: true,
      available: false,
      path: "",
      default_branch: "dev",
      declared_default_branch: "dev",
      prod_branch: "main",
    });
    const listRepoBranches = vi.fn(() => Promise.reject(badRequest("no clone")));
    const setRepoSettings = vi.fn(() => new Promise<never>(() => undefined));
    const { host } = await mountApp("/settings/projects", {
      api: server({ listRepos: () => Promise.resolve([repo]), listRepoBranches, setRepoSettings }),
    });
    await until(() => host.querySelector('[aria-label="Edit api"]') !== null);
    await click(button(host, "Edit api"));
    expect(listRepoBranches).not.toHaveBeenCalled();
    expect(picker(host).disabled).toBe(true);
    expect(picker(host).value).toBe("dev");
    expect(shows(host, "Refresh from GitHub")).toBe(false);
    await type(host, "Checks of api", "make test\n");
    await click(button(host, "Save repo"));
    expect(setRepoSettings).toHaveBeenCalledWith("api", { checks: ["make test"] });
  });

  it("stays open with what was typed while it saved", async () => {
    const answer = deferred<RepoSettingsSaved>();
    const setRepoSettings = vi.fn(() => answer.promise);
    const repo = (clean: string | null) => [makeRepo("api", { declared: true, clean })];
    const host = await open({ listRepos: () => Promise.resolve(repo(null)), setRepoSettings });
    await type(host, "Set-up of api", "make install");
    await click(button(host, "Save repo"));
    await type(host, "Clean of api", "make clean");
    answer.resolve({
      repos: repo(null),
      status: { home_repo: "/home/me/home", repos_file_uncommitted: true },
    });
    await until(() => shows(host, "Save repo"));
    expect(find<HTMLInputElement>(host, '[aria-label="Clean of api"]').value).toBe("make clean");
    await click(button(host, "Save repo"));
    expect(setRepoSettings).toHaveBeenLastCalledWith("api", {
      setup: "make install",
      clean: "make clean",
    });
  });

  it("can remove a declared branch when the branches cannot be listed", async () => {
    const setRepoSettings = vi.fn(() => new Promise<never>(() => undefined));
    const host = await open({
      listRepos: () =>
        Promise.resolve([makeRepo("api", { declared: true, declared_default_branch: "gone" })]),
      listRepoBranches: () => Promise.reject(badRequest("no origin")),
      setRepoSettings,
    });
    await pick(host, "");
    await click(button(host, "Save repo"));
    expect(setRepoSettings).toHaveBeenCalledWith("api", { default_branch: "" });
  });

  it("marks a declared branch that origin does not have", async () => {
    const host = await open({
      listRepos: () =>
        Promise.resolve([makeRepo("api", { declared: true, declared_default_branch: "trunk" })]),
    });
    expect(picker(host).value).toBe("trunk");
    expect(picker(host).selectedOptions[0]?.textContent).toBe("trunk (not on origin)");
  });

  describe("a reply that comes after its editor was left", () => {
    const repos = (base: string) => [
      makeRepo("api", { declared: false, default_branch: base }),
      makeRepo("web", { declared: true, default_branch: "main" }),
    ];
    const pending = async () => {
      const answer = deferred<ReturnType<typeof repos>>();
      const host = await open({
        listRepos: () => Promise.resolve(repos("main")),
        refreshDefaultBranch: () => answer.promise,
        setDefaultBranch: () => answer.promise,
      });
      return { host, answer };
    };
    const shown = (host: HTMLElement) =>
      until(() => host.textContent?.includes("The default branch of api is next.") === true);

    it.each([
      ["the repos it knew", (all: Repo[]) => all],
      ["its own repo only", (all: Repo[]) => all.filter((repo) => repo.id === "api")],
    ])("keeps what is typed in another repo, answered with %s", async (_what, answered) => {
      const { host, answer } = await pending();
      await click(button(host, "Refresh from GitHub"));
      await click(button(host, "Edit web"));
      await type(host, "Clean of web", "rm -rf target");
      answer.resolve(answered(repos("next")));
      await shown(host);
      expect(find<HTMLInputElement>(host, '[aria-label="Clean of web"]').value).toBe(
        "rm -rf target",
      );
    });

    it("keeps the branch picked in the same editor opened again", async () => {
      const { host, answer } = await pending();
      await click(button(host, "Save repo"));
      await click(button(host, "Cancel"));
      await click(button(host, "Edit api"));
      await until(() => !picker(host).disabled);
      await pick(host, "dev");
      answer.resolve(repos("next"));
      await shown(host);
      expect(picker(host).value).toBe("dev");
    });
  });

  it("has nothing to save when the branches cannot be listed", async () => {
    const host = await open({
      listRepoBranches: () => Promise.reject(badRequest("no remote named origin")),
    });
    expect(find(host, '[role="alert"]').textContent).toContain("no remote named origin");
    expect(button(host, "Save repo").disabled).toBe(true);
  });
});

describe("sorting the tables of the settings", () => {
  const cells = (host: HTMLElement, table: string) =>
    [...host.querySelectorAll(`[role="table"][aria-label="${table}"] [role="row"]`)]
      .slice(1)
      .map((row) => row.querySelector('[role="cell"]')?.textContent?.trim() ?? "");

  it("sorts the shortcuts by action and by keys", async () => {
    const { host } = await mountApp("/settings/shortcuts", { api: server() });
    const actions = () => cells(host, "Shortcuts");
    const collate = (a: string, b: string) =>
      a.localeCompare(b, undefined, { sensitivity: "base", numeric: true });
    const original = actions();
    await expectSortCycle(
      host,
      "Action",
      actions,
      [...original].sort(collate),
      [...original].sort(collate).reverse(),
    );
    await clickHeader(host, "Keys");
    expect(actions()).not.toEqual(original);
    expect([...actions()].sort()).toEqual([...original].sort());
  });

  it("sorts the scheduled tasks by name, and a task never run goes last by its last run", async () => {
    const ran = {
      id: "r1",
      at: 5,
      cause: "schedule",
      outcome: "started",
      session_id: null,
      session_status: null,
      detail: null,
    } as const;
    const list = [
      makeAutomation("a1", { name: "Nightly deps", last_run: ran }),
      makeAutomation("a2", { name: "Weekly report", last_run: null }),
      makeAutomation("a3", { name: "Audit", last_run: { ...ran, at: 2 } }),
    ];
    const { host } = await mountApp("/settings/scheduled", {
      api: server({ listAutomations: () => Promise.resolve(list) }),
    });
    await until(() => cells(host, "Scheduled tasks").length === 3);
    const names = () => cells(host, "Scheduled tasks");
    await expectSortCycle(
      host,
      "Task",
      names,
      ["Audit", "Nightly deps", "Weekly report"],
      ["Weekly report", "Nightly deps", "Audit"],
    );
    await clickHeader(host, "Last run");
    expect(names()).toEqual(["Audit", "Nightly deps", "Weekly report"]);
    await clickHeader(host, "Last run");
    expect(names()).toEqual(["Nightly deps", "Audit", "Weekly report"]);
  });

  it("sorts the repos of the projects page, those without a value last", async () => {
    const { host } = await mountApp("/settings/projects", {
      api: server({
        listRepos: () =>
          Promise.resolve([
            makeRepo("web", { default_branch: "main" }),
            makeRepo("api", { default_branch: null }),
            makeRepo("infra", { default_branch: "develop" }),
          ]),
      }),
    });
    const names = () => cells(host, "Repos");
    await until(() => names().length === 3);
    await expectSortCycle(host, "Repo", names, ["api", "infra", "web"], ["web", "infra", "api"]);
    await clickHeader(host, "Branches");
    expect(names()).toEqual(["infra", "web", "api"]);
    await clickHeader(host, "Branches");
    expect(names()).toEqual(["web", "infra", "api"]);
  });
});

describe("an agent's file at full size", () => {
  const FILE = {
    text: "---\nname: reviewer\ndescription: Reads a diff.\n---\n\n# Reviewer\n\nChecks **every** line <b>x</b>.\n",
    truncated: false,
  };
  const entries = [
    makeCatalogEntry("agent", "reviewer", "Reads a diff."),
    makeCatalogEntry("skill", "archify", "Draws diagrams.", "project"),
  ];
  const catalogApi = (patch: Partial<Api> = {}) =>
    server({
      listCatalog: () => Promise.resolve(entries),
      readCatalogFile: vi.fn(() => Promise.resolve(FILE)),
      ...patch,
    });
  const dialog = () => find(document.body, '[role="dialog"]');
  const dialogOpen = () => document.body.querySelector('[role="dialog"]') !== null;
  const press = (key: string) => {
    document.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true }));
    flush();
  };

  it("opens the file by its identity, shows the front matter and the Markdown, and closes", async () => {
    const api = catalogApi();
    const { host } = await mountApp("/settings/agents", { api });
    await until(() => host.textContent?.includes("Reads a diff.") === true);
    expect(dialogOpen()).toBe(false);
    await click(find(host, 'a[href="/settings/agents?open=agent%2Fuser%2Freviewer"]'));
    await until(() => dialog().textContent?.includes("Checks") === true);
    expect(api.readCatalogFile).toHaveBeenCalledWith("agent", "reviewer", "user");
    expect(window.location.search).toBe("?open=agent%2Fuser%2Freviewer");
    const text = dialog().textContent ?? "";
    expect(text).toContain("reviewer");
    expect(text).toContain("agent · Yours");
    expect(find(dialog(), '[aria-label="Front matter"]').textContent).toContain("name: reviewer");
    // The Markdown is drawn, and what looks like HTML in it stays text.
    expect(find(dialog(), "strong").textContent).toBe("every");
    expect(dialog().querySelector("b")).toBeNull();
    expect(text).toContain("<b>x</b>");

    await click(button(dialog(), "Raw"));
    expect(find(dialog(), '[aria-label="Raw text"]').textContent).toBe(FILE.text);
    expect(dialog().querySelector('[aria-label="Front matter"]')).toBeNull();

    await click(button(dialog(), "Close"));
    expect(dialogOpen()).toBe(false);
    expect(window.location.search).toBe("");
  });

  it("opens again from a link, such as after a reload, and Escape closes it", async () => {
    const api = catalogApi();
    const { host } = await mountApp("/settings/agents?open=skill%2Fproject%2Farchify", { api });
    await until(dialogOpen);
    await until(() => dialog().textContent?.includes("Checks") === true);
    expect(api.readCatalogFile).toHaveBeenCalledWith("skill", "archify", "project");
    expect(dialog().textContent).toContain("skill · Home repo");
    press("Escape");
    expect(dialogOpen()).toBe(false);
    expect(window.location.search).toBe("");
    expect(host.textContent).toContain("Draws diagrams.");
  });

  it("offers Zed and VS Code for the entry's file, in the row and in the dialog", async () => {
    const { host } = await mountApp("/settings/agents", { api: catalogApi() });
    await until(() => host.textContent?.includes("Reads a diff.") === true);
    const zed = 'a[aria-label="Open in Zed"]';
    expect(find(host, zed).getAttribute("href")).toBe(
      "zed://file/home/me/.claude/agents/reviewer.md",
    );
    expect(find(host, 'a[aria-label="Open in VS Code"]').getAttribute("href")).toBe(
      "vscode://file/home/me/.claude/agents/reviewer.md",
    );
    await click(find(host, 'a[href="/settings/agents?open=agent%2Fuser%2Freviewer"]'));
    await until(() => dialog().querySelector(zed) !== null);
    expect(find(dialog(), 'a[aria-label="Open in VS Code"]').getAttribute("href")).toBe(
      "vscode://file/home/me/.claude/agents/reviewer.md",
    );
  });

  it("says that the file is cut, and shows what the server said when it cannot be read", async () => {
    const readCatalogFile = vi.fn(() => Promise.resolve({ text: "# Big\n", truncated: true }));
    const first = await mountApp("/settings/agents?open=agent%2Fuser%2Freviewer", {
      api: catalogApi({ readCatalogFile }),
    });
    await until(() => dialog().textContent?.includes("Big") === true);
    expect(find(dialog(), '[role="status"]').textContent).toContain("first part");
    first.host.remove();
    press("Escape");

    const refused = () => Promise.reject(badRequest("the file of reviewer is not text"));
    await mountApp("/settings/agents?open=agent%2Fuser%2Freviewer", {
      api: catalogApi({ readCatalogFile: refused }),
    });
    await until(() => dialog().querySelector('[role="alert"]') !== null);
    expect(find(dialog(), '[role="alert"]').textContent).toBe("the file of reviewer is not text");
  });

  it("fills the screen on a phone", async () => {
    const { host } = await mountApp("/settings/agents?open=agent%2Fuser%2Freviewer", {
      api: catalogApi(),
      width: PHONE,
    });
    await until(dialogOpen);
    expect(host).toBeDefined();
    expect(find(document.body, '[role="dialog"]').parentElement?.className).not.toContain(" p-4");
  });
});
