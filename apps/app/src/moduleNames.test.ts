import { describe, expect, it } from "vite-plus/test";

/** Every `.ts` and `.tsx` file of the app, as `./folder/name.ext` (the files are not loaded). */
const files = Object.keys(import.meta.glob("./**/*.{ts,tsx}"));

describe("module names", () => {
  // macOS and Windows do not tell `Problems.tsx` from `problems.ts`: an import of `./Problems`
  // then reads the other file and the build fails there, while Linux and CI pass.
  it("never differ only by letter case or by extension, in one folder", () => {
    expect(files.length).toBeGreaterThan(100);
    const seen = new Map<string, string>();
    const clashes: string[] = [];
    for (const path of files) {
      const key = path.replace(/\.tsx?$/, "").toLowerCase();
      const other = seen.get(key);
      if (other !== undefined) clashes.push(`${other} / ${path}`);
      seen.set(key, path);
    }
    expect(clashes).toEqual([]);
  });
});
