import type { PairedBrowserInfo } from "@calin/client/gen/PairedBrowserInfo";
import { describe, expect, it } from "vite-plus/test";
import {
  accountDevices,
  describeUserAgent,
  pairedDevices,
  revocationOf,
  tokenNameProblem,
} from "./devices";

const FIREFOX_LINUX = "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0";
const SAFARI_IPHONE =
  "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1";

const browser = (patch: Partial<PairedBrowserInfo>): PairedBrowserInfo => ({
  id: "b1",
  paired_with: "first",
  user_agent: FIREFOX_LINUX,
  paired_at: 1,
  last_seen_at: 2,
  current: false,
  ...patch,
});

describe("a device's name", () => {
  it("is the browser and its system, or the raw text cut short", () => {
    expect(describeUserAgent(FIREFOX_LINUX)).toBe("Firefox on Linux");
    expect(describeUserAgent(SAFARI_IPHONE)).toBe("Safari on iOS");
    expect(describeUserAgent("Mozilla/5.0 (Windows NT 10.0) Chrome/120.0 Edg/120.0")).toBe(
      "Edge on Windows",
    );
    expect(describeUserAgent(null)).toBe("Unknown browser");
    expect(describeUserAgent("  ")).toBe("Unknown browser");
    expect(describeUserAgent("curl/8.0")).toBe("curl/8.0");
    expect(describeUserAgent("x".repeat(100))).toBe(`${"x".repeat(59)}…`);
  });
});

describe("a token's name", () => {
  it("is 1 to 80 characters, an emoji counting once", () => {
    expect(tokenNameProblem("  ")).toBe("Give the token a name.");
    expect(tokenNameProblem("😀".repeat(80))).toBeUndefined();
    expect(tokenNameProblem("x".repeat(81))).toBe("Keep the name to 80 characters.");
  });
});

describe("the paired browsers", () => {
  it("say how each paired, and keep the only one", () => {
    const [only] = pairedDevices([browser({ current: true })]);
    expect(only.label).toBe("Firefox on Linux");
    expect(only.title).toBe(FIREFOX_LINUX);
    expect(only.kindLabel).toBe("First browser, no code");
    expect(only.kept).toMatch(/only paired browser stays/);

    const two = pairedDevices([
      browser({ current: true }),
      browser({ id: "b2", paired_with: "code", user_agent: null, last_seen_at: null }),
    ]);
    expect(two.map((one) => one.kept)).toEqual([undefined, undefined]);
    expect(two[1]).toMatchObject({
      label: "Unknown browser",
      kindLabel: "Paired with a code",
      lastSeen: null,
      current: false,
    });
    // A browser paired before Calin recorded how.
    expect(pairedDevices([browser({ paired_with: null })])[0].kindLabel).toBe("Paired browser");
  });

  it("are revoked with a warning that says what is lost, sharper for this browser", () => {
    const [mine, other] = pairedDevices([
      browser({ current: true }),
      browser({ id: "b2", current: false }),
    ]);
    const self = revocationOf(mine);
    expect(self.title).toBe("Revoke this browser?");
    expect(self.text).toMatch(/cannot start tasks.*until it pairs again/);
    const them = revocationOf(other);
    expect(them.title).toBe("Revoke “Firefox on Linux”?");
    expect(them.action).toBe("Revoke Firefox on Linux");
    expect(them.text).toMatch(/at once/);
  });
});

describe("the signed-in browsers and device tokens", () => {
  it("come sessions first, then tokens, and sign out this browser by its own words", () => {
    const devices = accountDevices(
      [
        {
          id: "s1",
          user_agent: SAFARI_IPHONE,
          created_at: 1,
          last_used_at: 2,
          current: true,
        },
      ],
      [{ id: "t1", name: "Laptop CLI", created_at: 3, last_used_at: null }],
    );
    expect(devices.map((one) => [one.kind, one.label, one.current])).toEqual([
      ["session", "Safari on iOS", true],
      ["token", "Laptop CLI", false],
    ]);
    expect(devices.every((one) => one.kept === undefined)).toBe(true);
    expect(revocationOf(devices[0]).confirm).toBe("Sign out");
    expect(revocationOf(devices[1]).title).toBe("Revoke the token “Laptop CLI”?");
  });
});
