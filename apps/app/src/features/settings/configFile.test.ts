import type { Settings } from "@calin/client/gen/Settings";
import { describe, expect, it } from "vite-plus/test";
import { CONFIG_KEYS, loadUi, pickConfig, readConfig, type UiState } from "../../app/ui";
import {
  buildConfig,
  CONFIG_FORMAT,
  configFileName,
  diffSettings,
  parseConfig,
  settingsPatch,
} from "./configFile";

const NOW = new Date("2026-12-08T10:00:00.000Z");

const settings = (patch: Partial<Settings> = {}): Settings => ({
  home_repo: "/home/a/home",
  scan_roots: ["/home/a/code"],
  clone_root: null,
  max_parallel: 4,
  default_runner: null,
  default_models: {},
  default_efforts: {},
  default_permission_mode: "autonomous",
  github_refresh_minutes: 5,
  roles: [{ name: "planner", instructions: "Plan it.", description: "", hint: "" }],
  fallback: { enabled: false, order: [] },
  ...patch,
});

/** A browser with configuration AND working state. */
const state = (): UiState =>
  loadUi({
    folded: { "settings-work": true },
    hidden: { left: true, right: false },
    lists: {
      issues: { mine: false, picked: true, sort: { column: "title", direction: "asc" } },
    },
    panels: { left: 300 },
    columns: { issues: { title: 420 }, pulls: { title: 240 } },
    columnOrder: { issues: ["Updated", "Issue"], "settings:Shortcuts": ["Keys", "Action"] },
    shortcuts: { new: { code: "KeyP", ctrl: true, shift: true } },
    openTasks: ["s1", "s2"],
    drafts: { "task-s1": "half a thought" },
    places: { s1: { at: "/tasks/s1/flow" } },
  });

const exported = (ui: UiState = state()) =>
  buildConfig({ interface: pickConfig(ui), server: settings(), appVersion: "9.9.9", now: NOW });

/** Every key name in an object, at any depth, except the names the user chose (table and column ids). */
function keyNames(value: unknown, into: string[] = []): string[] {
  if (typeof value === "object" && value !== null) {
    for (const [key, inner] of Object.entries(value)) {
      into.push(key);
      keyNames(inner, into);
    }
  }
  return into;
}

describe("the exported configuration", () => {
  it("carries the configuration keys and no working state", () => {
    const file = exported();
    expect(file.calin_config).toBe(CONFIG_FORMAT);
    expect(file.exported_at).toBe("2026-12-08T10:00:00.000Z");
    expect(file.app_version).toBe("9.9.9");
    expect(Object.keys(file.interface as object).sort()).toEqual([...CONFIG_KEYS].sort());
    const text = JSON.stringify(file);
    for (const working of ["openTasks", "drafts", "places", "half a thought", "/tasks/s1/flow"]) {
      expect(text).not.toContain(working);
    }
  });

  it("has no key that looks like a credential", () => {
    const names = keyNames(exported());
    expect(names).toContain("title");
    const bad = names.filter((name) => /token|secret|key|password|cookie/i.test(name));
    expect(bad).toEqual([]);
  });

  it("holds only the parts asked for", () => {
    expect(buildConfig({ server: settings(), now: NOW })).not.toHaveProperty("interface");
    expect(buildConfig({ interface: {}, now: NOW })).not.toHaveProperty("server");
    expect(configFileName(NOW)).toBe("calin-config-2026-12-08.json");
  });
});

describe("reading a file", () => {
  const read = (file: unknown) => parseConfig(JSON.stringify(file));

  it("restores widths, sorts and folds (round trip)", () => {
    const result = read(exported());
    if (!result.ok) throw new Error(result.message);
    const back = result.config.interface;
    const ui = state();
    expect(back).toEqual(pickConfig(ui));
    expect(result.config.exportedAt).toBe("2026-12-08T10:00:00.000Z");
    expect(result.config.appVersion).toBe("9.9.9");
    expect(result.config.server).toEqual(JSON.parse(JSON.stringify(settings())));
  });

  it("carries the column order of each table, and reads it as strings only", () => {
    const file = exported();
    expect((file.interface as Record<string, unknown>).columnOrder).toEqual({
      issues: ["Updated", "Issue"],
      "settings:Shortcuts": ["Keys", "Action"],
    });
    const back = read(file);
    if (!back.ok) throw new Error(back.message);
    expect(back.config.interface?.columnOrder).toEqual({
      issues: ["Updated", "Issue"],
      "settings:Shortcuts": ["Keys", "Action"],
    });
    const broken = read({
      calin_config: 1,
      interface: { columnOrder: { issues: ["Repo", 7, null] } },
    });
    if (!broken.ok) throw new Error(broken.message);
    expect(broken.config.interface).toEqual({ columnOrder: { issues: ["Repo"] } });
  });

  it("carries the changed shortcuts, and leaves out those that are broken or clash", () => {
    const shortcuts = (file: unknown) => {
      const result = read(file);
      if (!result.ok) throw new Error(result.message);
      return result.config.interface?.shortcuts;
    };
    expect(shortcuts(exported())).toEqual({ new: { code: "KeyP", ctrl: true, shift: true } });
    const home = { code: "KeyG", alt: true };
    const bad = { new: { code: "KeyK", ctrl: true }, search: { code: 7 }, home };
    expect(shortcuts({ calin_config: 1, interface: { shortcuts: bad } })).toEqual({ home });
    expect(
      shortcuts({ calin_config: 1, interface: { folded: {}, shortcuts: [1] } }),
    ).toBeUndefined();
  });

  it("ignores unknown keys and working state in the file", () => {
    const result = read({
      calin_config: 1,
      interface: {
        columns: { issues: { title: 500 } },
        openTasks: ["x"],
        drafts: { a: "b" },
        places: { x: { at: "y" } },
        nonsense: 1,
      },
      server: { max_parallel: 2, device_token: "abc", nonsense: 1 },
      extra: true,
    });
    if (!result.ok) throw new Error(result.message);
    expect(result.config.interface).toEqual({ columns: { issues: { title: 500 } } });
    expect(result.config.server).toEqual({ max_parallel: 2 });
  });

  it("checks the values like the stored state: a width is clamped, a wrong shape is skipped", () => {
    const result = read({
      calin_config: 1,
      interface: { columns: { issues: { title: 99999 } }, panels: "wide", folded: { a: "yes" } },
    });
    if (!result.ok) throw new Error(result.message);
    // `folded` is a record whose values are all wrong: the reader keeps none of them.
    expect(result.config.interface).toEqual({ columns: { issues: { title: 960 } }, folded: {} });
  });

  it("refuses broken JSON, a foreign file, a newer version and an empty one", () => {
    expect(parseConfig("{nope")).toEqual({
      ok: false,
      message: "This file is not valid JSON, so nothing was read.",
    });
    expect(read({ hello: 1 })).toMatchObject({
      ok: false,
      message: expect.stringContaining("not a Calin"),
    });
    expect(read([1])).toMatchObject({ ok: false });
    expect(read({ calin_config: 2, interface: {} })).toMatchObject({
      ok: false,
      message: expect.stringContaining("version 2"),
    });
    expect(read({ calin_config: 1, interface: {}, server: {} })).toMatchObject({ ok: false });
  });
});

describe("the server part", () => {
  const incoming = { max_parallel: 2, home_repo: "/other/home", scan_roots: ["/home/a/code"] };

  it("lists the settings that differ, old to new, and flags the paths", () => {
    const changes = diffSettings(settings(), incoming);
    expect(changes.map(({ key, from, to, path }) => ({ key, from, to, path }))).toEqual([
      { key: "home_repo", from: "/home/a/home", to: "/other/home", path: true },
      { key: "max_parallel", from: "4", to: "2", path: false },
    ]);
  });

  it("reads a missing value as not set", () => {
    const [change] = diffSettings(settings({ github_project: undefined }), {
      github_project: "me/1",
    });
    expect(change).toMatchObject({ from: "not set", to: "me/1" });
  });

  it("patches only the checked groups", () => {
    const changes = diffSettings(settings(), incoming);
    expect(settingsPatch(changes, { others: true, paths: false })).toEqual({ max_parallel: 2 });
    expect(settingsPatch(changes, { others: false, paths: true })).toEqual({
      home_repo: "/other/home",
    });
    expect(settingsPatch(changes, { others: false, paths: false })).toEqual({});
  });
});

describe("CONFIG_KEYS", () => {
  it("drives export and import: a key added to a copy of the list goes both ways", () => {
    const keys = [...CONFIG_KEYS, "order"];
    const withOrder = { ...state(), order: { issues: ["title", "state"] } };
    const file = pickConfig(withOrder as UiState, keys);
    expect(file.order).toEqual({ issues: ["title", "state"] });
    // A state reader that knows the new key, as `loadUi` will once the key is added there.
    const load = (stored: unknown) => ({
      ...loadUi(stored),
      order: (stored as { order?: unknown }).order ?? {},
    });
    expect(readConfig(file, keys, load).order).toEqual({ issues: ["title", "state"] });
    expect(readConfig(file, [...CONFIG_KEYS], load)).not.toHaveProperty("order");
  });

  it("holds no working state", () => {
    for (const working of ["openTasks", "drafts", "places"]) {
      expect(CONFIG_KEYS as readonly string[]).not.toContain(working);
    }
  });
});
