import { describe, expect, it } from "vite-plus/test";
import { loadPatchColors, patchColors } from "./fileDiff";
import { patchRows } from "./lineDiff";

const PATCH = [
  "@@ -10,2 +10,2 @@",
  " fn greet() {",
  '-    let old = "bye";',
  '+    let now = "hello";',
  "@@ -40 +40,2 @@",
  " // tail",
  "+const MORE: u8 = 1;",
  "",
].join("\n");

const textOf = (tokens: { text: string }[] | undefined) => tokens?.map((t) => t.text).join("");
const coloured = (tokens: { class: string }[] | undefined) =>
  tokens?.some((t) => t.class !== "") ?? false;

describe("patchColors", () => {
  it("colours each side at its own line numbers, hunk by hunk", async () => {
    const colors = await loadPatchColors("src/greeting.rs", patchRows(PATCH));
    expect(textOf(colors.old[10])).toBe('    let old = "bye";');
    expect(textOf(colors.new[10])).toBe('    let now = "hello";');
    expect(textOf(colors.new[9])).toBe("fn greet() {");
    expect(textOf(colors.new[40])).toBe("const MORE: u8 = 1;");
    for (const tokens of [colors.old[10], colors.new[10], colors.new[9], colors.new[40]]) {
      expect(coloured(tokens)).toBe(true);
    }
    // The second hunk is coloured on its own: its comment is a comment, and nothing lies between.
    expect(colors.new[39]).toEqual([{ text: "// tail", class: "text-code-comment" }]);
    expect(colors.new[11]).toBeUndefined();
    expect(colors.new[0]).toBeUndefined();
  });

  it("has no colours without a grammar or without lines", async () => {
    expect(patchColors(patchRows(PATCH), undefined)).toEqual({ old: [], new: [] });
    expect(await loadPatchColors("notes.unknown-kind", patchRows(PATCH))).toEqual({
      old: [],
      new: [],
    });
    expect(await loadPatchColors("src/greeting.rs", [])).toEqual({ old: [], new: [] });
  });
});
