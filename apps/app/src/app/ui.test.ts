import { readStored } from "@calin/client/storage";
import { flush } from "solid-js";
import { describe, expect, it } from "vite-plus/test";
import { DEFAULT_VIEW } from "../features/github/model";
import { createUiStore, loadUi, MAX_OPEN_TASKS, UI_KEY } from "./ui";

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
      store.setListView("issues", { mine: true, label: "bug" });
      store.setListView("issues", { sort: "created-asc" });
      flush();
      expect(store.listView("issues")).toEqual({ mine: true, label: "bug", sort: "created-asc" });
      expect(store.listView("pulls").mine).toBe(false);
    });
    expect(loadUi().lists.issues).toEqual({ mine: true, label: "bug", sort: "created-asc" });
    expect(loadUi({ lists: { pulls: { sort: 4 } } }).lists.pulls.sort).toBe("updated-desc");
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
    });
    expect(loadUi("garbage").openTasks).toEqual([]);
  });
});
