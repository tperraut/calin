import { describe, expect, it } from "vite-plus/test";
import { TOOLS } from "./address";
import { SHORTCUTS, keysFor } from "./keys";
import { TOOL_LOOK } from "./tools";

describe("TOOL_LOOK", () => {
  it("writes a tool's key from the shortcut table, never by hand", () => {
    for (const shortcut of SHORTCUTS) {
      if ((TOOLS as readonly string[]).includes(shortcut.id)) {
        const tool = shortcut.id as (typeof TOOLS)[number];
        expect(TOOL_LOOK[tool].tooltip.endsWith(` · ${keysFor(shortcut.id)}`)).toBe(true);
      }
    }
  });

  it("says nothing of a key for a tool without one", () => {
    expect(TOOL_LOOK.editor.tooltip).toBe("Editor");
    expect(TOOL_LOOK.flow.tooltip).not.toContain("·");
  });
});
