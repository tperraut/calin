import { describe, expect, it } from "vite-plus/test";
import type { Address } from "./address";
import { keyAction } from "./keys";

const press = (
  code: string,
  modifiers: { alt?: boolean; ctrl?: boolean; meta?: boolean } = {},
) => ({
  code,
  altKey: modifiers.alt ?? false,
  ctrlKey: modifiers.ctrl ?? false,
  metaKey: modifiers.meta ?? false,
  shiftKey: false,
});
const inbox: Address = { view: "inbox" };
const task: Address = { view: "task", task: "s1", tool: "flow", panel: "files" };

describe("keyAction", () => {
  it("opens a new task on ALT N and search on CTRL K", () => {
    expect(keyAction(press("KeyN", { alt: true }), inbox)).toEqual({ go: "/new" });
    expect(keyAction(press("KeyK", { ctrl: true }), inbox)).toEqual({ go: "/search" });
    expect(keyAction(press("KeyK", { meta: true }), inbox)).toEqual({ go: "/search" });
  });

  it("shows or hides the panels on ALT E and ALT A", () => {
    expect(keyAction(press("KeyE", { alt: true }), inbox)).toEqual({ toggle: "left" });
    expect(keyAction(press("KeyA", { alt: true }), inbox)).toEqual({ toggle: "right" });
  });

  it("opens a task's tools on ALT C, S and T, keeping its panel (Changes shows its list)", () => {
    expect(keyAction(press("KeyC", { alt: true }), task)).toEqual({
      go: "/tasks/s1/changes?panel=changes",
    });
    expect(keyAction(press("KeyT", { alt: true }), task)).toEqual({
      go: "/tasks/s1/terminal?panel=files",
    });
    expect(keyAction(press("KeyC", { alt: true }), inbox)).toBeUndefined();
  });

  it("leaves other keys alone", () => {
    expect(keyAction(press("KeyN"), inbox)).toBeUndefined();
    expect(keyAction(press("KeyN", { alt: true, ctrl: true }), inbox)).toBeUndefined();
  });
});
