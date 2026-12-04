import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import type { FolderListing } from "@calin/client/gen/FolderListing";
import type { FolderScan } from "@calin/client/gen/FolderScan";
import type { HomeCalls } from "../state/app";
import { click, control, find, findByText, mount, type, unmountAll, until } from "../test/render";
import { crumbs, FolderPicker } from "./FolderPicker";
import { AddReposFlow, HomeSetupFlow } from "./HomeSetup";

afterEach(unmountAll);

const listing = (path: string, folders: Array<[string, boolean]>): FolderListing => ({
  path,
  parent: path === "/" ? null : path.split("/").slice(0, -1).join("/") || "/",
  home: "/home/me",
  git: false,
  folders: folders.map(([name, git]) => ({ name, git })),
  truncated: false,
});

/** A disk with a home folder that holds `code`, which holds two clones. */
const disk: Record<string, FolderListing> = {
  "/home/me": listing("/home/me", [["code", false]]),
  "/home/me/code": listing("/home/me/code", [
    ["api", true],
    ["web", true],
  ]),
};

const listFolders = vi.fn<HomeCalls["listFolders"]>((path) => {
  const found = disk[path ?? "/home/me"];
  return found ? Promise.resolve(found) : Promise.reject(new Error(`${path} does not exist.`));
});

function calls(patch: Partial<HomeCalls> = {}): HomeCalls {
  const refused = () => Promise.reject(new Error("not stubbed"));
  return {
    listFolders,
    previewHome: refused,
    setUp: refused,
    scanFolder: refused,
    addRepos: refused,
    homeStatus: () =>
      Promise.resolve({ home_repo: "/home/me/home", repos_file_uncommitted: false }),
    commitHomeRepos: refused,
    ...patch,
  };
}

const settle = () => until(() => !document.querySelector('[aria-busy="true"]'));

describe("FolderPicker", () => {
  it("names each folder on the way to a path", () => {
    expect(crumbs("/home/me")).toEqual([
      { name: "/", path: "/" },
      { name: "home", path: "/home" },
      { name: "me", path: "/home/me" },
    ]);
    expect(crumbs("/")).toEqual([{ name: "/", path: "/" }]);
  });

  it("starts at the home, opens a folder, marks clones and selects where it is", async () => {
    const onSelect = vi.fn();
    const host = mount(() => (
      <FolderPicker
        label="Choose a folder"
        list={listFolders}
        onSelect={onSelect}
        onCancel={() => {}}
      />
    ));
    await settle();
    expect(listFolders).toHaveBeenLastCalledWith(undefined, false);
    await click(findByText(host, "button", "code"));
    await settle();
    const rows = [...host.querySelectorAll("ul li button")].map((row) => row.textContent);
    expect(rows).toEqual(["Parent folder", "apigit repo", "webgit repo"]);
    expect(find(host, '[aria-current="location"]').textContent).toBe("code");
    await click(findByText(host, "button", "Select this folder"));
    expect(onSelect).toHaveBeenCalledWith("/home/me/code");
  });

  it("goes to a typed path, says why it cannot, and closes on Escape", async () => {
    const onCancel = vi.fn();
    const host = mount(() => (
      <FolderPicker
        label="Choose a folder"
        list={listFolders}
        onSelect={() => {}}
        onCancel={onCancel}
      />
    ));
    await settle();
    type(control(host, "Go to folder"), "/nowhere");
    await click(findByText(host, "button", "Go"));
    await settle();
    expect(find(host, '[role="alert"]').textContent).toBe("/nowhere does not exist.");
    await click(findByText(host, "button", "Parent folder"));
    find(host, "section").dispatchEvent(
      new KeyboardEvent("keydown", { key: "Escape", bubbles: true }),
    );
    expect(onCancel).toHaveBeenCalled();
  });
});

describe("HomeSetupFlow", () => {
  it("shows what will be written before it sets anything up", async () => {
    const setUp = vi.fn<HomeCalls["setUp"]>().mockResolvedValue({
      path: "/home/me/home",
      initialized: true,
      created: [".calin/repos.yaml"],
      kept: [],
      settings: {
        home_repo: "/home/me/home",
        scan_roots: [],
        clone_root: null,
        max_parallel: null,
        default_runner: null,
        default_models: {},
        fallback: { enabled: false, order: [] },
      },
    });
    const previewHome = vi.fn<HomeCalls["previewHome"]>().mockResolvedValue({
      path: "/home/me/home",
      exists: false,
      git_init: true,
      create: [".calin/repos.yaml", "README.md"],
      keep: [],
    });
    const host = mount(() => <HomeSetupFlow home={calls({ previewHome, setUp })} />);
    type(control(host, "Folder"), "/home/me/home");
    await click(findByText(host, "button", "Show what will be written"));
    const plan = find(host, '[data-part="home-plan"]');
    expect(plan.textContent).toContain("create the folder;");
    expect(plan.textContent).toContain("git init");
    expect(plan.textContent).toContain(".calin/repos.yaml");
    expect(plan.textContent).toContain("Nothing is overwritten and nothing is committed");
    expect(setUp).not.toHaveBeenCalled();
    await click(findByText(host, "button", "Set up the home repo here"));
    expect(setUp).toHaveBeenCalledWith("/home/me/home");
  });

  it("says why a folder cannot be used", async () => {
    const previewHome = vi
      .fn<HomeCalls["previewHome"]>()
      .mockRejectedValue(new Error("/x is a file, not a directory."));
    const host = mount(() => <HomeSetupFlow home={calls({ previewHome })} />);
    type(control(host, "Folder"), "/x");
    await click(findByText(host, "button", "Show what will be written"));
    expect(find(host, '[role="alert"]').textContent).toBe("/x is a file, not a directory.");
  });
});

describe("AddReposFlow", () => {
  const scan: FolderScan = {
    path: "/home/me/code",
    repos: [
      { name: "api", path: "/home/me/code/api", url: "git@x:me/api.git", declared: false },
      { name: "notes", path: "/home/me/code/notes", url: null, declared: true },
      { name: "web", path: "/home/me/code/web", url: null, declared: false },
    ],
    notes: [],
  };

  it("lists what a folder holds, ticks what is new, adds it, and commits only on request", async () => {
    const scanFolder = vi.fn<HomeCalls["scanFolder"]>().mockResolvedValue(scan);
    const addRepos = vi.fn<HomeCalls["addRepos"]>().mockResolvedValue({
      added: ["api"],
      status: { home_repo: "/home/me/home", repos_file_uncommitted: true },
    });
    const commitHomeRepos = vi.fn<HomeCalls["commitHomeRepos"]>().mockResolvedValue({
      commit: "abc",
      status: { home_repo: "/home/me/home", repos_file_uncommitted: false },
    });
    const host = mount(() => (
      <AddReposFlow
        home={calls({ scanFolder, addRepos, commitHomeRepos })}
        homeRepo="/home/me/home"
      />
    ));
    // Picked with Browse…: scanned at once.
    await click(findByText(host, "button", "Browse…"));
    await settle();
    await click(findByText(host, "button", "code"));
    await settle();
    await click(findByText(host, "button", "Scan this folder"));
    expect(scanFolder).toHaveBeenCalledWith("/home/me/code");
    const boxes = [
      ...host.querySelectorAll<HTMLInputElement>('ul[aria-label="Repos found"] input'),
    ];
    expect(boxes.map((box) => [box.checked, box.disabled])).toEqual([
      [true, false],
      [false, true],
      [true, false],
    ]);
    expect(host.textContent).toContain("already in the list");
    await click(boxes[2]);
    await click(findByText(host, "button", "Add 1 repo to the home repo"));
    expect(addRepos).toHaveBeenCalledWith({
      folder: "/home/me/code",
      paths: ["/home/me/code/api"],
    });
    expect(host.textContent).toContain("Added api to .calin/repos.yaml.");
    const uncommitted = find(host, '[data-part="home-uncommitted"]');
    expect(uncommitted.textContent).toContain("uncommitted changes");
    expect(commitHomeRepos).not.toHaveBeenCalled();
    await click(findByText(uncommitted, "button", "Commit"));
    expect(commitHomeRepos).toHaveBeenCalledTimes(1);
    expect(host.querySelector('[data-part="home-uncommitted"]')).toBeNull();
  });
});
