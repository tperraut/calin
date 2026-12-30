import { describe, expect, it } from "vite-plus/test";
import { sizeParts, sizeWords } from "./sizes";

describe("sizes", () => {
  it("writes bytes, kilobytes, megabytes and gigabytes", () => {
    expect(sizeWords(12)).toBe("12 B");
    expect(sizeWords(1025)).toBe("2 KB");
    expect(sizeWords(1.5 * 1024 * 1024)).toBe("1.5 MB");
    expect(sizeWords(1.25 * 1024 ** 3)).toBe("1.3 GB");
  });

  it("splits the number from the unit", () => {
    expect(sizeParts(85 * 1024 * 1024)).toEqual({ value: "85.0", unit: "MB" });
  });

  it("drops the decimal of a hundred gigabytes and more when asked", () => {
    expect(sizeWords(846.4 * 1024 ** 3, true)).toBe("846 GB");
    expect(sizeWords(99.94 * 1024 ** 3, true)).toBe("99.9 GB");
    expect(sizeWords(846.4 * 1024 ** 3)).toBe("846.4 GB");
  });

  it("rounds megabytes to whole numbers when asked", () => {
    expect(sizeWords(85.4 * 1024 * 1024, true)).toBe("85 MB");
    expect(sizeWords(1.25 * 1024 ** 3, true)).toBe("1.3 GB");
    expect(sizeParts(142 * 1024 * 1024, true)).toEqual({ value: "142", unit: "MB" });
  });
});
