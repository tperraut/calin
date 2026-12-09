// Moving a table's columns: by dragging a header's label, by the keyboard, and back to the
// defaults. Run on the issues table (its rows are written by `GridRow`) and on a settings table
// (the shared `Table`); every table goes through the same `Grid`.
import type { Api } from "@calin/client/api/http";
import { makeRepo } from "@calin/client/testing/fixtures";
import { makeWorkIssue } from "@calin/client/testing/work";
import { flush } from "solid-js";
import { beforeEach, describe, expect, it } from "vite-plus/test";
import { UI_KEY } from "../app/ui";
import { mountApp, PHONE, until } from "../test/app";
import { find } from "../test/render";

const ALL = { mine: false, picked: true };
const store = (extra: Record<string, unknown> = {}) =>
  localStorage.setItem(UI_KEY, JSON.stringify({ lists: { issues: ALL, pulls: ALL }, ...extra }));
beforeEach(() => store());

const api = (): Partial<Api> => ({
  listWorkIssues: () =>
    Promise.resolve({
      viewer: "me",
      problems: [],
      updated_at: 1,
      items: [
        makeWorkIssue("api", 1, { title: "First issue", author: "me" }),
        makeWorkIssue("api", 2, { title: "Second issue", author: "me" }),
      ],
    }),
  listWorkPullRequests: () => Promise.resolve({ items: [], problems: [], updated_at: 1 }),
  listRepos: () => Promise.resolve([makeRepo("api")]),
});

const DEFAULT = ["Repo", "Issue", "State", "Label", "Created", "Updated", "Pull requests", "Task"];

const table = (host: HTMLElement) => find(host, '[role="table"]');
const headers = (host: HTMLElement) =>
  [...table(host).querySelectorAll<HTMLElement>("[data-column]")].map((one) => one.dataset.column);
const header = (host: HTMLElement, id: string) => find(host, `[data-column="${id}"]`);
const bodyRows = (host: HTMLElement) => [...table(host).querySelectorAll('[role="row"]')].slice(1);
const cellsOf = (row: Element) => [...row.querySelectorAll('[role="cell"]')];
const tracks = (host: HTMLElement) =>
  table(host).style.getPropertyValue("--grid-columns").split(" ");
const stored = () => JSON.parse(localStorage.getItem(UI_KEY) ?? "{}") as Record<string, unknown>;

/** Gives every header cell a 100 px box in the order shown: happy-dom has no layout. */
function layout(host: HTMLElement) {
  const box = (left: number, width: number) =>
    ({
      left,
      right: left + width,
      top: 0,
      bottom: 40,
      width,
      height: 40,
      x: left,
      y: 0,
      toJSON: () => ({}),
    }) as DOMRect;
  const cells = [...table(host).querySelectorAll<HTMLElement>("[data-column]")];
  cells.forEach((cell, at) => (cell.getBoundingClientRect = () => box(at * 100, 100)));
  find(table(host), '[role="row"]').getBoundingClientRect = () => box(0, cells.length * 100);
}

const fire = (target: EventTarget, type: string, init: MouseEventInit = {}) => {
  target.dispatchEvent(new MouseEvent(type, { bubbles: true, button: 0, ...init }));
  flush();
};
const key = (target: EventTarget, name: string, init: KeyboardEventInit = {}) => {
  target.dispatchEvent(new KeyboardEvent("keydown", { key: name, bubbles: true, ...init }));
  flush();
};
/** Presses the middle of `id`'s header, moves to `x`, and lets go there (or not, with `drop` false). */
function drag(host: HTMLElement, id: string, x: number, drop = true, y = 20) {
  layout(host);
  const cell = header(host, id);
  const at = headers(host).indexOf(id) * 100 + 50;
  fire(cell, "pointerdown", { clientX: at, clientY: y });
  fire(cell, "pointermove", { clientX: x, clientY: y });
  if (drop) fire(cell, "pointerup", { clientX: x, clientY: y });
}

const MOVED = ["Repo", "Updated", "Issue", "State", "Label", "Created", "Pull requests", "Task"];

async function issues() {
  const app = await mountApp("/github/issues", { api: api() });
  await until(() => bodyRows(app.host).length === 2);
  return app;
}

describe("dragging a header's label on the issues table", () => {
  it("moves the column, and every row's cells follow", async () => {
    const { host } = await issues();
    expect(headers(host)).toEqual(DEFAULT);
    // Updated is the sixth box; Issue's middle is at 150, so x = 120 is the boundary before Issue.
    drag(host, "Updated", 120);
    expect(headers(host)).toEqual(MOVED);
    for (const row of bodyRows(host)) {
      const cells = cellsOf(row);
      expect(cells).toHaveLength(8);
      expect(cells[1].textContent).not.toContain("issue");
      expect(cells[2].textContent).toContain("issue #");
      expect(cells[0].textContent).toContain("api");
      expect(cells[7].textContent).toContain("No task");
    }
    // The lines and the template follow too: eight tracks, the fluid one now third.
    expect(tracks(host)).toHaveLength(8);
    expect(tracks(host)[2]).toContain("minmax");
    expect(table(host).querySelectorAll('[role="separator"]')).toHaveLength(7);
  });

  it("shows where the column will land while it is dragged, and nothing after it ends", async () => {
    const { host } = await issues();
    drag(host, "Updated", 120, false);
    const marker = find(host, "[data-drop-marker]");
    expect(marker.style.left).toBe("100px");
    expect(header(host, "Updated").style.transform).toBe("translateX(-430px)");
    fire(header(host, "Updated"), "pointerup", { clientX: 120, clientY: 20 });
    expect(host.querySelector("[data-drop-marker]")).toBeNull();
    expect(header(host, "Updated").style.transform).toBe("");
  });

  it("drops at the end when the pointer goes past the last column", async () => {
    const { host } = await issues();
    drag(host, "Repo", 5000);
    expect(headers(host)).toEqual([...DEFAULT.slice(1), "Repo"]);
  });

  it("keeps the order and restores it when the page is opened again", async () => {
    const { host } = await issues();
    drag(host, "Updated", 120);
    expect(stored().columnOrder).toEqual({ issues: MOVED });
    const again = await mountApp("/github/issues", { api: api() });
    await until(() => bodyRows(again.host).length === 2);
    expect(headers(again.host)).toEqual(MOVED);
  });

  it("is a click that sorts when the press moves less than the threshold", async () => {
    const { host } = await issues();
    drag(host, "Updated", 553);
    expect(headers(host)).toEqual(DEFAULT);
    header(host, "Updated").querySelector("button")!.click();
    flush();
    expect(
      header(host, "Updated").querySelector('[role="columnheader"]')!.getAttribute("aria-sort"),
    ).toBe("ascending");
  });

  it("never sorts at the end of a drag, and sorts on the next click", async () => {
    const { host } = await issues();
    drag(host, "Updated", 120);
    const button = header(host, "Updated").querySelector("button")!;
    button.click();
    flush();
    expect(host.querySelector('[aria-sort="ascending"], [aria-sort="descending"]')).toBeNull();
    fire(button, "pointerdown", { clientX: 150 });
    fire(button, "pointerup", { clientX: 150 });
    button.click();
    flush();
    expect(host.querySelector('[aria-sort="ascending"]')).not.toBeNull();
  });

  it("is cancelled by Escape and by a release outside the header row", async () => {
    const { host } = await issues();
    drag(host, "Updated", 120, false);
    key(window, "Escape");
    fire(header(host, "Updated"), "pointerup", { clientX: 120, clientY: 20 });
    expect(headers(host)).toEqual(DEFAULT);
    expect(host.querySelector("[data-drop-marker]")).toBeNull();
    drag(host, "Updated", 120, true, 400);
    expect(headers(host)).toEqual(DEFAULT);
    expect(stored().columnOrder ?? {}).toEqual({});
  });

  it("still resizes from a separator and never reorders", async () => {
    const { host } = await issues();
    layout(host);
    const before = tracks(host);
    const border = find(table(host), '[role="separator"][aria-label="Resize State and Label"]');
    fire(border, "pointerdown", { clientX: 300, clientY: 20 });
    fire(border, "pointermove", { clientX: 320, clientY: 20 });
    fire(border, "pointerup", { clientX: 320, clientY: 20 });
    expect(headers(host)).toEqual(DEFAULT);
    expect(tracks(host)[2]).not.toBe(before[2]);
    expect(stored().columnOrder ?? {}).toEqual({});
  });

  it("follows the pointer through a whole drag, move after move, down to the smallest width", async () => {
    const { host } = await issues();
    layout(host);
    // State is 64 px (88 with its padding), Label after it. A real drag is many small moves on
    // the separator that was pressed: each one must count, not only the first.
    const border = find(table(host), '[role="separator"][aria-label="Resize State and Label"]');
    const [, , state, label] = tracks(host).map((track) => Number.parseInt(track, 10));
    fire(border, "pointerdown", { clientX: 300, clientY: 20 });
    for (const x of [296, 290, 284, 280]) fire(border, "pointermove", { clientX: x, clientY: 20 });
    expect(border.isConnected).toBe(true);
    // Only State changes size: Label, after the border, keeps its width and moves with it.
    expect(tracks(host).slice(2, 4)).toEqual([`${state - 20}px`, `${label}px`]);
    // Far to the left: State stops at the smallest width (32 px and its padding), not before.
    fire(border, "pointermove", { clientX: 0, clientY: 20 });
    expect(tracks(host).slice(2, 4)).toEqual(["56px", `${label}px`]);
    // And to the right it widens, pushing the columns after it, which keep their widths.
    const after = tracks(host).slice(3);
    fire(border, "pointermove", { clientX: 400, clientY: 20 });
    fire(border, "pointerup", { clientX: 400, clientY: 20 });
    expect(tracks(host)[2]).toBe(`${state + 100}px`);
    expect(tracks(host).slice(3)).toEqual(after);
  });

  it("sizes the column that is on the left of the border in the new order", async () => {
    const { host } = await issues();
    drag(host, "Updated", 120);
    // Repo (96) and Updated (72) are now neighbours: the border between them sizes Repo.
    const border = find(table(host), '[role="separator"][aria-label="Resize Repo and Updated"]');
    expect(tracks(host).slice(0, 2)).toEqual(["120px", "96px"]);
    key(border, "ArrowRight");
    expect(tracks(host).slice(0, 2)).toEqual(["136px", "96px"]);
    expect(
      table(host).querySelector('[role="separator"][aria-label="Resize Updated and Issue"]'),
    ).not.toBeNull();
    expect(table(host).querySelector('[aria-label="Resize Repo and Issue"]')).toBeNull();
  });
});

describe("moving a column with the keyboard", () => {
  it("moves it one place with Alt and an arrow, says so, and keeps the focus", async () => {
    const { host } = await issues();
    const button = header(host, "State").querySelector("button")!;
    button.focus();
    key(button, "ArrowLeft", { altKey: true });
    expect(headers(host).slice(0, 3)).toEqual(["Repo", "State", "Issue"]);
    expect(find(host, '[role="status"][aria-live="polite"]').textContent).toBe(
      "State moved to position 2 of 8",
    );
    expect(document.activeElement).toBe(button);
    key(button, "ArrowRight", { altKey: true });
    expect(headers(host)).toEqual(DEFAULT);
    expect(stored().columnOrder ?? {}).toEqual({});
    // A plain arrow does nothing, and a column at the end stays.
    key(button, "ArrowLeft");
    expect(headers(host)).toEqual(DEFAULT);
    const first = header(host, "Repo").querySelector("button")!;
    key(first, "ArrowLeft", { altKey: true });
    expect(headers(host)).toEqual(DEFAULT);
    expect(find(host, '[role="status"]').textContent).toBe("Repo stays at position 1 of 8");
  });
});

describe("resetting the columns", () => {
  it("is off until something differs, then brings back order and widths", async () => {
    const { host } = await issues();
    const reset = () => find<HTMLButtonElement>(host, 'button[aria-label="Reset columns"]');
    expect(reset().disabled).toBe(true);
    drag(host, "Updated", 120);
    expect(reset().disabled).toBe(false);
    key(
      find(table(host), '[role="separator"][aria-label="Resize Repo and Updated"]'),
      "ArrowRight",
    );
    reset().click();
    flush();
    expect(headers(host)).toEqual(DEFAULT);
    expect(tracks(host).slice(0, 2)).toEqual(["120px", expect.stringContaining("minmax")]);
    expect(reset().disabled).toBe(true);
    expect(stored().columnOrder).toEqual({});
    expect(stored().columns).toEqual({});
  });

  it("is on when only a width differs", async () => {
    const { host } = await issues();
    key(find(table(host), '[role="separator"][aria-label="Resize State and Label"]'), "ArrowRight");
    expect(find<HTMLButtonElement>(host, 'button[aria-label="Reset columns"]').disabled).toBe(
      false,
    );
  });
});

describe("a saved order", () => {
  it("leaves out columns that are gone and puts a new one at its default place", async () => {
    store({ columnOrder: { issues: ["Task", "Gone", "Updated", "Repo", "Issue", "Label"] } });
    const { host } = await issues();
    // State, Created and Pull requests are not in the saved list: each goes after its default
    // predecessor.
    expect(headers(host)).toEqual([
      "Task",
      "Updated",
      "Pull requests",
      "Repo",
      "Issue",
      "State",
      "Label",
      "Created",
    ]);
  });

  it("does not change the phone's Sort by list", async () => {
    store({ columnOrder: { issues: MOVED } });
    const { host } = await mountApp("/github/issues", { api: api(), width: PHONE });
    await until(() => host.querySelector('select[aria-label="Sort by"]') !== null);
    const options = [...host.querySelectorAll('select[aria-label="Sort by"] option')].map(
      (one) => one.textContent,
    );
    expect(options).toEqual([
      "Default order",
      "Repo",
      "Issue",
      "State",
      "Label",
      "Created",
      "Updated",
      "Pull requests",
      "Task",
    ]);
  });
});

describe("a table of the settings pages", () => {
  const shortcuts = async () => {
    const app = await mountApp("/settings/shortcuts");
    await until(() => bodyRows(app.host).length > 0);
    return app;
  };

  it("moves a column by drag, with the cells of every row, and keeps it", async () => {
    const { host } = await shortcuts();
    expect(headers(host)).toEqual(["Action", "Keys"]);
    drag(host, "Keys", 20);
    expect(headers(host)).toEqual(["Keys", "Action"]);
    for (const row of bodyRows(host))
      expect(cellsOf(row)[0].querySelector(".font-code")).not.toBeNull();
    expect(stored().columnOrder).toEqual({ "settings:Shortcuts": ["Keys", "Action"] });
    const again = await mountApp("/settings/shortcuts");
    await until(() => bodyRows(again.host).length > 0);
    expect(headers(again.host)).toEqual(["Keys", "Action"]);
  });

  it("moves by keyboard and resets", async () => {
    const { host } = await shortcuts();
    const button = header(host, "Keys").querySelector("button")!;
    key(button, "ArrowLeft", { altKey: true });
    expect(headers(host)).toEqual(["Keys", "Action"]);
    expect(find(host, '[role="status"]').textContent).toBe("Keys moved to position 1 of 2");
    find<HTMLButtonElement>(host, 'button[aria-label="Reset columns"]').click();
    flush();
    expect(headers(host)).toEqual(["Action", "Keys"]);
  });
});
