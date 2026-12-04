import { describe, expect, it } from "vite-plus/test";
import { languageOf, languageOfFence } from "./languages";

describe("languages", () => {
  it("knows a file by its extension or its name", () => {
    expect(languageOf("src/main.rs")).toBe("rust");
    expect(languageOf("Dockerfile")).toBe("dockerfile");
    expect(languageOf("notes")).toBeUndefined();
  });

  it("knows a fenced block by the name or the extension it gives", () => {
    expect(languageOfFence("rust")).toBe("rust");
    expect(languageOfFence("rs")).toBe("rust");
    expect(languageOfFence(" TS ")).toBe("typescript");
    expect(languageOfFence("bash")).toBe("shell");
    expect(languageOfFence("")).toBeUndefined();
    expect(languageOfFence("klingon")).toBeUndefined();
  });
});
