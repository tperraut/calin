import { describe, expect, it } from "vite-plus/test";
import { TOOLS } from "./address";
import { SHORTCUTS, keysFor, shortcutsWith } from "./keys";
import { toolTooltip } from "./tools";

describe("toolTooltip", () => {
  it("writes a tool's key from the shortcut table, never by hand", () => {
    const written = TOOLS.filter((tool) => SHORTCUTS.some((one) => one.id === tool));
    expect(written.length).toBeGreaterThan(0);
    for (const tool of written) {
      expect(toolTooltip(tool, SHORTCUTS).endsWith(` · ${keysFor(tool, SHORTCUTS)}`)).toBe(true);
    }
  });

  it("follows a changed key", () => {
    const changed = shortcutsWith({ changes: { code: "KeyG", alt: true } });
    expect(toolTooltip("changes", changed)).toBe("Changes · ALT G");
  });

  it("says nothing of a key for a tool without one", () => {
    expect(toolTooltip("editor", SHORTCUTS)).toBe("Editor");
    expect(toolTooltip("flow", SHORTCUTS)).not.toContain("·");
  });
});
