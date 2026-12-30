import { readStored } from "@calin/client/storage";
import { flush } from "solid-js";
import { describe, expect, it } from "vite-plus/test";
import { DEFAULT_VIEW } from "../features/github/model";
import { keysFor } from "./keys";
import {
  COLUMN_WIDTH,
  CONFIG_KEYS,
  createUiStore,
  loadUi,
  MAX_DRAFT_CHARS,
  MAX_DRAFTS,
  MAX_PLACES,
  PANEL_SIZE,
  TASK_AT,
  UI_KEY,
  type UiStore,
} from "./ui";

// Writes happen in event handlers in the app; here, outside any owner, as they would there.
function withStore(run: (store: ReturnType<typeof createUiStore>) => void) {
  run(createUiStore());
}

describe("the UI store", () => {
  it("folds a section and remembers it in this browser", () => {
    withStore((store) => {
      expect(store.isFolded("tasks")).toBe(false);
      store.toggleFold("tasks");
      flush();
      expect(store.isFolded("tasks")).toBe(true);
    });
    expect(loadUi().folded).toEqual({ tasks: true });
  });

  it("starts a section folded when that is its default", () => {
    withStore((store) => {
      expect(store.isFolded("tasks:archived", true)).toBe(true);
      store.toggleFold("tasks:archived", true);
      flush();
      expect(store.isFolded("tasks:archived", true)).toBe(false);
    });
  });

  it("remembers how each GitHub table is filtered and sorted", () => {
    withStore((store) => {
      const sort = { column: "Created", direction: "asc" } as const;
      // All is kept only as a choice; a table nobody touched stays on Mine, the default.
      store.setListView("issues", { mine: false, picked: true });
      store.setListView("issues", { sort });
      flush();
      expect(store.listView("issues")).toEqual({ mine: false, picked: true, sort });
      expect(store.listView("pulls").mine).toBe(true);
    });
    expect(loadUi().lists.issues).toEqual({
      mine: false,
      picked: true,
      sort: { column: "Created", direction: "asc" },
    });
    expect(loadUi({ lists: { pulls: { sort: 4 } } }).lists.pulls.sort).toBeUndefined();
  });

  it("hides and shows a panel", () => {
    withStore((store) => {
      store.togglePanel("right");
      flush();
      expect(store.isHidden("right")).toBe(true);
      expect(store.isHidden("left")).toBe(false);
    });
    expect(readStored(UI_KEY)).toMatchObject({ hidden: { left: false, right: true } });
  });

  it("remembers the preview panel's width, within its limits", () => {
    expect(loadUi().panels).toEqual({});
    withStore((store) => {
      expect(store.panelSize("preview")).toBe(PANEL_SIZE.preview.initial);
      store.setPanelSize("preview", 99999);
      flush();
      expect(store.panelSize("preview")).toBe(PANEL_SIZE.preview.max);
      store.setPanelSize("preview", 700);
      flush();
    });
    expect(loadUi().panels).toEqual({ preview: 700 });
    expect(loadUi({ panels: { preview: 5 } }).panels).toEqual({ preview: PANEL_SIZE.preview.min });
  });

  it("remembers the message box's height, within its limits, beside the panel widths", () => {
    withStore((store) => {
      expect(store.panelSize("composer")).toBe(PANEL_SIZE.composer.initial);
      store.setPanelSize("composer", 99999);
      store.setPanelSize("left", 300);
      flush();
      expect(store.panelSize("composer")).toBe(PANEL_SIZE.composer.max);
      store.setPanelSize("composer", 200);
      flush();
    });
    expect(loadUi().panels).toEqual({ left: 300, composer: 200 });
    expect(loadUi({ panels: { composer: 1 } }).panels).toEqual({
      composer: PANEL_SIZE.composer.min,
    });
    // Settings stored before the height existed still load.
    expect(loadUi({ panels: { left: 320 } }).panels).toEqual({ left: 320 });
  });

  it("remembers the width of a panel and of a column, and resets them", () => {
    withStore((store) => {
      expect(store.panelSize("left")).toBe(PANEL_SIZE.left.initial);
      store.setPanelSize("left", 333.4);
      store.setColumnWidth("issues", "State", 120);
      flush();
      expect(store.panelSize("left")).toBe(333);
      expect(store.panelSize("right")).toBe(PANEL_SIZE.right.initial);
      expect(store.columnWidths("issues")).toEqual({ State: 120 });
      expect(store.columnWidths("pulls")).toEqual({});
    });
    expect(loadUi().panels).toEqual({ left: 333 });
    expect(loadUi().columns).toEqual({ issues: { State: 120 } });
    withStore((store) => {
      store.setPanelSize("left", undefined);
      store.setColumnWidth("issues", "State", undefined);
      flush();
      expect(store.panelSize("left")).toBe(PANEL_SIZE.left.initial);
      expect(store.columnWidths("issues")).toEqual({});
    });
  });

  it("clamps sizes on load and ignores what is not a size", () => {
    const state = loadUi({
      panels: { left: 99999, right: "wide" },
      columns: { issues: { State: 1, Issue: 99999, Label: "x", Task: null }, pulls: 4 },
    });
    expect(state.panels).toEqual({ left: PANEL_SIZE.left.max });
    expect(state.columns).toEqual({
      issues: { State: COLUMN_WIDTH.min, Issue: COLUMN_WIDTH.max },
    });
    expect(loadUi({ panels: { left: Number.NaN } }).panels).toEqual({});
    expect(loadUi({ panels: "x", columns: [] })).toMatchObject({ panels: {}, columns: {} });
  });

  it("keeps a column order per table and brings back the default with none", () => {
    withStore((store) => {
      expect(store.columnOrder("issues")).toEqual([]);
      store.setColumnOrder("issues", ["Updated", "Issue"]);
      store.setColumnWidth("issues", "Issue", 300);
      flush();
      expect(store.columnOrder("issues")).toEqual(["Updated", "Issue"]);
    });
    expect(loadUi().columnOrder).toEqual({ issues: ["Updated", "Issue"] });
    withStore((store) => {
      store.setColumnOrder("pulls", ["CI"]);
      store.resetColumns("issues");
      flush();
      expect(store.columnOrder("issues")).toEqual([]);
      expect(store.columnWidths("issues")).toEqual({});
      expect(store.columnOrder("pulls")).toEqual(["CI"]);
      store.setColumnOrder("pulls", undefined);
      flush();
      expect(store.columnOrder("pulls")).toEqual([]);
    });
    expect(loadUi().columnOrder).toEqual({});
  });

  it("reads a stored column order as strings only, within bounds", () => {
    const long = "x".repeat(81);
    const many = Array.from({ length: 60 }, (_, at) => `c${at}`);
    const state = loadUi({
      columnOrder: {
        issues: ["Repo", 3, "Repo", "", long, null, "Issue"],
        pulls: "CI",
        empty: [],
        many,
      },
    });
    expect(state.columnOrder.issues).toEqual(["Repo", "Issue"]);
    expect("pulls" in state.columnOrder).toBe(false);
    expect("empty" in state.columnOrder).toBe(false);
    expect(state.columnOrder.many).toHaveLength(40);
    expect(loadUi({ columnOrder: [] }).columnOrder).toEqual({});
  });

  it("keeps changed shortcuts, refuses clashing ones and forgets a reset", () => {
    const keysOfNew = (store: UiStore) => keysFor("new", store.shortcuts());
    const altP = { code: "KeyP", alt: true };
    withStore((store) => {
      expect(keysOfNew(store)).toBe("CTRL J");
      expect(store.setShortcut("new", altP)).toBeUndefined();
      flush();
      expect(keysOfNew(store)).toBe("ALT P");
      expect(store.setShortcut("search", altP)).toBe("ALT P is already used by New task.");
      flush();
      expect(store.isShortcutChanged("search")).toBe(false);
    });
    expect(loadUi().shortcuts).toEqual({ new: altP });
    withStore((store) => {
      expect(keysOfNew(store)).toBe("ALT P");
      store.setShortcut("new", undefined);
      flush();
      expect(keysOfNew(store)).toBe("CTRL J");
      store.setShortcut("new", { code: "KeyJ", ctrl: true });
    });
    expect(loadUi().shortcuts).toEqual({});
  });

  it("drops what it cannot read", () => {
    // `openTasks` is what an older build stored for the tabs the top bar had: it is ignored.
    expect(loadUi({ folded: { a: "yes", b: true }, hidden: "no", openTasks: [1, "t1"] })).toEqual({
      folded: { b: true },
      hidden: { left: false, right: false },
      lists: { issues: DEFAULT_VIEW, pulls: DEFAULT_VIEW },
      drafts: {},
      newTask: { options: {}, files: [] },
      places: {},
      panels: {},
      columns: {},
      columnOrder: {},
      shortcuts: {},
    });
    expect(loadUi("garbage").folded).toEqual({});
    expect(
      loadUi({
        drafts: { a: "text", b: 3, c: "" },
        places: { t1: { at: "/tasks/t1/terminal", bad: 4 }, t2: "no", t3: { x: 1 } },
      }),
    ).toMatchObject({ drafts: { a: "text" }, places: { t1: { at: "/tasks/t1/terminal" } } });
  });

  it("reads the task being written field by field", () => {
    const file = { id: "f1", name: "shot.png", content_type: "image/png", size: 3 };
    const { newTask } = loadUi({
      newTask: {
        options: {
          role: 4,
          planner: { runner: "claude", model: 1, effort: "huge" },
          permission: "everything",
          autoResume: false,
          advisor: "yes",
          preferences: { idle_handoff: "never", check_output: true },
        },
        files: [
          { at: 5, attachment: file },
          { at: "5", attachment: file },
          { at: 5, attachment: { id: "f2" } },
          null,
        ],
      },
    });
    expect(newTask).toEqual({
      options: {
        planner: { runner: "claude" },
        autoResume: false,
        preferences: { check_output: true },
      },
      files: [{ at: 5, attachment: file }],
    });
    for (const broken of [null, "x", [], { options: 1, files: {} }]) {
      const kept = loadUi({ newTask: broken }).newTask;
      expect(kept.files).toEqual([]);
      expect(kept.options.role).toBeUndefined();
    }
  });

  it("keeps a draft until it is emptied, and the newest few", () => {
    withStore((store) => {
      store.setDraft("new", "Fix the build");
      flush();
      expect(store.draft("new")).toBe("Fix the build");
      expect(store.draft("chat:a1")).toBe("");
      store.setDraft("new", "");
      flush();
      expect(store.draft("new")).toBe("");
      for (let n = 0; n <= MAX_DRAFTS; n += 1) store.setDraft(`k${n}`, `text ${n}`);
      store.setDraft("k1", "again");
      store.setDraft("long", "x".repeat(MAX_DRAFT_CHARS + 5));
      flush();
      expect(store.draft("k0")).toBe("");
      expect(store.draft("k2")).toBe("");
      expect(store.draft("k3")).toBe("text 3");
      expect(store.draft("k1")).toBe("again");
      expect(store.draft("long")).toHaveLength(MAX_DRAFT_CHARS);
    });
    expect(Object.keys(loadUi().drafts)).toHaveLength(MAX_DRAFTS);
  });

  it("keeps where the user was in each task", () => {
    withStore((store) => {
      store.setPlace("t1", TASK_AT, "/tasks/t1/changes");
      store.setPlace("t1", "artifact", "a7");
      store.setPlace("t2", TASK_AT, "/tasks/t2/terminal");
      flush();
      expect(store.place("t1", "artifact")).toBe("a7");
      store.setPlace("t1", "artifact", undefined);
      flush();
      expect(store.place("t1", "artifact")).toBeUndefined();
      expect(store.place("t1", TASK_AT)).toBe("/tasks/t1/changes");
      for (let n = 0; n <= MAX_PLACES; n += 1) store.setPlace(`p${n}`, TASK_AT, "x");
      flush();
      expect(store.place("t1", TASK_AT)).toBeUndefined();
      expect(store.place(`p${MAX_PLACES}`, TASK_AT)).toBe("x");
    });
    expect(Object.keys(loadUi().places)).toHaveLength(MAX_PLACES);
  });
});

describe("configuration", () => {
  it("applies imported configuration live, saves it, and leaves working state alone", () => {
    withStore((store) => {
      store.setDraft("k", "typed");
      store.applyConfig({ columns: { issues: { title: 500 } }, drafts: { k: "zzz" }, bogus: 1 });
      flush();
      expect(store.columnWidths("issues")).toEqual({ title: 500 });
      expect(store.draft("k")).toBe("typed");
      expect(Object.keys(store.config()).sort()).toEqual([...CONFIG_KEYS].sort());
    });
    expect(loadUi().columns).toEqual({ issues: { title: 500 } });
  });
});
