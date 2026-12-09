import type { Api } from "@calin/client/api/http";
import { HttpError } from "@calin/client/api/http";
import type { FolderListing } from "@calin/client/gen/FolderListing";
import {
  makeHealth,
  makeRepo,
  makeRunner,
  makeSession,
  makeSettings,
} from "@calin/client/testing/fixtures";
import { flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../../test/app";
import { find, settle } from "../../test/render";
import { expectSortCycle } from "../../test/sorting";

const listing = (path: string, folders: { name: string; git: boolean }[] = []): FolderListing => ({
  path,
  parent: path === "/" ? null : "/home",
  home: "/home/me",
  git: false,
  folders,
  truncated: false,
});

const api = (patch: Partial<Api> = {}): Partial<Api> => ({
  listRepos: () => Promise.resolve([]),
  listRunners: () => Promise.resolve([makeRunner("claude", ["opus"], true)]),
  getSettings: () => Promise.resolve(makeSettings()),
  homeStatus: () => Promise.resolve({ home_repo: null, repos_file_uncommitted: false }),
  listFolders: (path) =>
    Promise.resolve(
      path === undefined
        ? listing("/home/me", [{ name: "code", git: false }])
        : listing(path, [{ name: "api", git: true }]),
    ),
  ...patch,
});

const main = (host: HTMLElement) => find(host, "main");
const button = (host: HTMLElement, text: string) =>
  [...host.querySelectorAll("button, a")].find((one) => one.textContent === text) as HTMLElement;
const settled = () => settle();

describe("the set-up page", () => {
  it("shows the three steps", async () => {
    const { host } = await mountApp("/setup", { api: api() });
    const text = main(host).textContent ?? "";
    for (const step of ["1 · Home repo", "2 · Repos", "3 · Doctor"]) expect(text).toContain(step);
    expect(button(host, "Choose a folder")).toBeDefined();
    expect(button(host, "Create a new one")).toBeDefined();
    expect((button(host, "Scan a folder") as HTMLButtonElement).disabled).toBe(true);
    expect(text).toContain("after step 1");
    expect(find(host, 'a[href="/settings/doctor"]').textContent).toBe("Open Doctor");
  });

  it("shows Doctor's own count of what needs the user", async () => {
    const { host } = await mountApp("/setup", {
      api: api({
        health: () =>
          Promise.resolve(
            makeHealth({
              version: "9.9.9",
              dry_run: false,
              runners: ["claude"],
              github_problem: "the gh CLI is not signed in",
            }),
          ),
        listRunners: () =>
          Promise.resolve([{ ...makeRunner("claude", ["opus"], true), signed_in: false }]),
      }),
    });
    await until(() => /\d warnings/.test(main(host).textContent ?? ""));
    expect(main(host).textContent).toContain("3 warnings");
  });

  it("sets up a home repo: pick a folder, read the plan, confirm", async () => {
    const previewHome = vi.fn((path: string) =>
      Promise.resolve({
        path,
        exists: true,
        git_init: false,
        create: [".calin/repos.yaml"],
        keep: ["README.md"],
      }),
    );
    const settings = makeSettings({ home_repo: "/home/me/code" });
    const setUpHome = vi.fn(() =>
      Promise.resolve({
        path: "/home/me/code",
        initialized: true,
        created: [],
        kept: [],
        settings,
      }),
    );
    const { host } = await mountApp("/setup", { api: api({ previewHome, setUpHome }) });
    button(host, "Choose a folder").click();
    await until(() => host.textContent?.includes("code") === true);
    find(host, '[aria-label="Folders"] button').click();
    await settled();
    expect(find(host, '[aria-label="Choose the home repo\'s folder"]').textContent).toContain(
      "/home/me/code",
    );
    button(host, "Use this folder").click();
    await until(() => previewHome.mock.calls.length === 1);
    expect(previewHome).toHaveBeenCalledWith("/home/me/code");
    await until(() => main(host).textContent?.includes("will:") === true);
    expect(main(host).textContent).toContain(".calin/repos.yaml");
    expect(main(host).textContent).toContain("use the git repo that is there");
    button(host, "Set up the home repo here").click();
    await until(() => setUpHome.mock.calls.length === 1);
    expect(setUpHome).toHaveBeenCalledWith("/home/me/code");
    await until(() => main(host).textContent?.includes("The home repo is /home/me/code.") === true);
  });

  it("creates a new home repo inside the folder shown", async () => {
    const previewHome = vi.fn((path: string) =>
      Promise.resolve({ path, exists: false, git_init: true, create: [], keep: [] }),
    );
    const { host } = await mountApp("/setup", { api: api({ previewHome }) });
    button(host, "Create a new one").click();
    await until(() => host.querySelector('input[aria-label="Name of the new folder"]') !== null);
    expect((button(host, "Create here") as HTMLButtonElement).disabled).toBe(true);
    const name = find<HTMLInputElement>(host, 'input[aria-label="Name of the new folder"]');
    name.value = "home";
    name.dispatchEvent(new Event("input", { bubbles: true }));
    flush();
    button(host, "Create here").click();
    await until(() => previewHome.mock.calls.length === 1);
    expect(previewHome).toHaveBeenCalledWith("/home/me/home");
    await until(() => main(host).textContent?.includes("create the folder") === true);
    expect(main(host).textContent).toContain("git init");
  });

  it("says why the folders could not be read, quoting the server", async () => {
    const listFolders = () =>
      Promise.reject(new HttpError(403, "this browser is not paired with Calin", true));
    const { host } = await mountApp("/setup", { api: api({ listFolders }) });
    button(host, "Choose a folder").click();
    await until(() => host.querySelector('[role="alert"]') !== null);
    expect(find(host, '[role="alert"]').textContent).toBe(
      "this browser is not paired with Calin How to pair this browser.",
    );
  });

  it("scans a folder and adds the repos ticked, then offers to commit", async () => {
    const scanFolder = vi.fn(() =>
      Promise.resolve({
        path: "/home/me/code",
        repos: [
          {
            name: "api",
            path: "/home/me/code/api",
            url: "git@github.com:acme/api.git",
            declared: false,
          },
          { name: "web", path: "/home/me/code/web", url: null, declared: true },
        ],
        notes: [],
      }),
    );
    const addRepos = vi.fn(() =>
      Promise.resolve({
        added: ["api"],
        status: { home_repo: "/home/me/home", repos_file_uncommitted: true },
      }),
    );
    const commitHomeRepos = vi.fn(() =>
      Promise.resolve({
        commit: "abc",
        status: { home_repo: "/home/me/home", repos_file_uncommitted: false },
      }),
    );
    const { host } = await mountApp("/setup", {
      api: api({
        getSettings: () => Promise.resolve(makeSettings({ home_repo: "/home/me/home" })),
        scanFolder,
        addRepos,
        commitHomeRepos,
      }),
    });
    await until(() => (button(host, "Scan a folder") as HTMLButtonElement).disabled === false);
    button(host, "Scan a folder").click();
    await until(() => button(host, "Scan this folder") !== undefined);
    button(host, "Scan this folder").click();
    await until(() => scanFolder.mock.calls.length === 1);
    await until(() => host.textContent?.includes("already in the list") === true);
    const boxes = [...host.querySelectorAll<HTMLInputElement>('[aria-label="Repos found"] input')];
    expect(boxes.map((box) => [box.checked, box.disabled])).toEqual([
      [true, false],
      [false, true],
    ]);
    button(host, "Add 1 repo").click();
    await until(() => addRepos.mock.calls.length === 1);
    expect(addRepos).toHaveBeenCalledWith({
      folder: "/home/me/code",
      paths: ["/home/me/code/api"],
    });
    await until(() => main(host).textContent?.includes("Added api.") === true);
    button(host, "Commit").click();
    await until(() => commitHomeRepos.mock.calls.length === 1);
    await until(() => main(host).textContent?.includes("uncommitted") !== true);
  });

  it("lists the repos with their set-up and checks, read-only, and says so", async () => {
    const { host } = await mountApp("/setup", {
      api: api({
        listRepos: () =>
          Promise.resolve([
            makeRepo("api", {
              setup: "cargo fetch",
              checks: ["make check"],
              default_branch: "main",
            }),
            makeRepo("infra", { available: false, path: "", url: "git@github.com:acme/infra.git" }),
          ]),
      }),
    });
    await until(() => main(host).textContent?.includes("cargo fetch") === true);
    const text = main(host).textContent ?? "";
    expect(text).toContain("make check");
    expect(text).toContain("Not on this machine");
    expect(text).toContain("Editing them here is not available yet");
    expect(main(host).querySelectorAll("input")).toHaveLength(0);
  });
});

describe("the repo table", () => {
  it("sorts by a header and goes back to the listed order", async () => {
    const { host } = await mountApp("/setup", {
      api: api({
        listRepos: () =>
          Promise.resolve([
            makeRepo("web", { default_branch: "main" }),
            makeRepo("api"),
            makeRepo("infra", { available: false, path: "" }),
          ]),
      }),
    });
    const names = () =>
      [...main(host).querySelectorAll('[role="table"] [role="row"]')]
        .slice(1)
        .map((row) => row.querySelector('[role="cell"]')?.textContent ?? "");
    await until(() => names().length === 3);
    await expectSortCycle(host, "Repo", names, ["api", "infra", "web"], ["web", "infra", "api"]);
  });
});

describe("the empty state", () => {
  it("shows the set-up in the centre of the desk while no repo is added", async () => {
    const { host } = await mountApp("/", { api: api() });
    await until(() => main(host).textContent?.includes("Set up Calin on this machine") === true);
  });

  it("shows the new-task page at home once a repo is added and a tool is there", async () => {
    const { host } = await mountApp("/", {
      api: api({ listRepos: () => Promise.resolve([makeRepo("api")]) }),
    });
    await until(() => main(host).querySelector("h1")?.textContent === "New task");
    // Home is the form itself: there is nowhere to cancel to.
    expect(main(host).querySelector('textarea[aria-label="What should be done"]')).not.toBeNull();
    expect([...main(host).querySelectorAll("a")].map((one) => one.textContent)).not.toContain(
      "Cancel",
    );
    expect(location.pathname).toBe("/");
    expect(main(host).textContent).not.toContain("Set up Calin on this machine");
  });

  it("shows the set-up when the server has no coding tool", async () => {
    const { host } = await mountApp("/", {
      api: api({
        listRepos: () => Promise.resolve([makeRepo("api")]),
        listRunners: () => Promise.resolve([makeRunner("mock", [], true)]),
        health: () => Promise.resolve(makeHealth({ version: "9.9.9", dry_run: false })),
      }),
    });
    await until(() => main(host).textContent?.includes("Set up Calin on this machine") === true);
  });

  it("says so on a phone, with a link to Set up", async () => {
    const { host } = await mountApp("/", {
      api: api(),
      width: PHONE,
      sessions: [makeSession("a", 1, { title: "A task" })],
    });
    await until(() => main(host).textContent?.includes("nothing to work with yet") === true);
    expect(find(main(host), 'a[href="/setup"]').textContent).toBe("Set up");
  });
});
