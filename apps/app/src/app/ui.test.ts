import { readStored } from "@calin/client/storage";
import { flush } from "solid-js";
import { describe, expect, it } from "vite-plus/test";
import { DEFAULT_VIEW } from "../features/github/model";
import {
  COLUMN_WIDTH,
  CONFIG_KEYS,
  createUiStore,
  loadUi,
  MAX_DRAFT_CHARS,
  MAX_DRAFTS,
  MAX_OPEN_TASKS,
  MAX_PLACES,
  PANEL_WIDTH,
  TASK_AT,
  UI_KEY,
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

  it("remembers the width of a panel and of a column, and resets them", () => {
    withStore((store) => {
      expect(store.panelWidth("left")).toBe(PANEL_WIDTH.left.initial);
      store.setPanelWidth("left", 333.4);
      store.setColumnWidth("issues", "State", 120);
      flush();
      expect(store.panelWidth("left")).toBe(333);
      expect(store.panelWidth("right")).toBe(PANEL_WIDTH.right.initial);
      expect(store.columnWidths("issues")).toEqual({ State: 120 });
      expect(store.columnWidths("pulls")).toEqual({});
    });
    expect(loadUi().panels).toEqual({ left: 333 });
    expect(loadUi().columns).toEqual({ issues: { State: 120 } });
    withStore((store) => {
      store.setPanelWidth("left", undefined);
      store.setColumnWidth("issues", "State", undefined);
      flush();
      expect(store.panelWidth("left")).toBe(PANEL_WIDTH.left.initial);
      expect(store.columnWidths("issues")).toEqual({});
    });
  });

  it("clamps sizes on load and ignores what is not a size", () => {
    const state = loadUi({
      panels: { left: 99999, right: "wide" },
      columns: { issues: { State: 1, Issue: 99999, Label: "x", Task: null }, pulls: 4 },
    });
    expect(state.panels).toEqual({ left: PANEL_WIDTH.left.max });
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

  it("keeps the last open tasks, each once", () => {
    withStore((store) => {
      for (let n = 0; n <= MAX_OPEN_TASKS; n += 1) {
        store.openTask(`t${n}`);
        flush();
      }
      store.openTask("t3");
      flush();
      expect(store.openTasks()).toEqual(["t1", "t2", "t3", "t4", "t5", "t6"]);
      store.closeTask("t3");
      flush();
      expect(store.openTasks()).toEqual(["t1", "t2", "t4", "t5", "t6"]);
    });
  });

  it("drops what it cannot read", () => {
    expect(loadUi({ folded: { a: "yes", b: true }, hidden: "no", openTasks: [1, "t1"] })).toEqual({
      folded: { b: true },
      hidden: { left: false, right: false },
      openTasks: ["t1"],
      lists: { issues: DEFAULT_VIEW, pulls: DEFAULT_VIEW },
      drafts: {},
      places: {},
      panels: {},
      columns: {},
      columnOrder: {},
    });
    expect(loadUi("garbage").openTasks).toEqual([]);
    expect(
      loadUi({
        drafts: { a: "text", b: 3, c: "" },
        places: { t1: { at: "/tasks/t1/ship", bad: 4 }, t2: "no", t3: { x: 1 } },
      }),
    ).toMatchObject({ drafts: { a: "text" }, places: { t1: { at: "/tasks/t1/ship" } } });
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
      store.setPlace("t2", TASK_AT, "/tasks/t2/ship");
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
      store.openTask("s1");
      store.setDraft("k", "typed");
      store.applyConfig({ columns: { issues: { title: 500 } }, openTasks: ["zzz"], bogus: 1 });
      flush();
      expect(store.columnWidths("issues")).toEqual({ title: 500 });
      expect(store.openTasks()).toEqual(["s1"]);
      expect(store.draft("k")).toBe("typed");
      expect(Object.keys(store.config()).sort()).toEqual([...CONFIG_KEYS].sort());
    });
    expect(loadUi().columns).toEqual({ issues: { title: 500 } });
    expect(loadUi().openTasks).toEqual(["s1"]);
  });
});
