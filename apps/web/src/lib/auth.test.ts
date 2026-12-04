import { describe, expect, it } from "vite-plus/test";
import { describeUserAgent, tokenNameProblem } from "./auth";

describe("describeUserAgent", () => {
  it("names common browsers and systems", () => {
    expect(
      describeUserAgent("Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0"),
    ).toBe("Firefox on Linux");
    expect(
      describeUserAgent(
        "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
      ),
    ).toBe("Chrome on Windows");
    expect(
      describeUserAgent(
        "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0",
      ),
    ).toBe("Edge on Windows");
    expect(
      describeUserAgent(
        "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1",
      ),
    ).toBe("Safari on iOS");
    expect(
      describeUserAgent(
        "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15",
      ),
    ).toBe("Safari on macOS");
    expect(
      describeUserAgent(
        "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36",
      ),
    ).toBe("Chrome on Android");
  });

  it("shows anything else as it is, cut short", () => {
    expect(describeUserAgent("curl/8.9.1")).toBe("curl/8.9.1");
    // A known browser on an unknown system, and a known system under an unknown browser.
    expect(describeUserAgent("Mozilla/5.0 (X11; FreeBSD amd64; rv:133.0) Firefox/133.0")).toBe(
      "Firefox",
    );
    expect(describeUserAgent("SomeBot/1.0 (Linux)")).toBe("SomeBot/1.0 (Linux)");
    const exact = `SomeClient/1.0 ${"x".repeat(45)}`;
    expect(describeUserAgent(exact)).toBe(exact);
    const long = `SomeClient/1.0 ${"x".repeat(100)}`;
    const shown = describeUserAgent(long);
    expect(shown).toHaveLength(60);
    expect(shown.endsWith("…")).toBe(true);
    expect(describeUserAgent(null)).toBe("Unknown browser");
    expect(describeUserAgent("  ")).toBe("Unknown browser");
  });
});

describe("tokenNameProblem", () => {
  it("wants 1 to 80 characters", () => {
    expect(tokenNameProblem("")).toBe("Give the token a name.");
    expect(tokenNameProblem("   ")).toBe("Give the token a name.");
    expect(tokenNameProblem("a")).toBeUndefined();
    expect(tokenNameProblem("é".repeat(80))).toBeUndefined();
    expect(tokenNameProblem("a".repeat(81))).toBe("Keep the name to 80 characters.");
  });
});
