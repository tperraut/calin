import { describe, expect, it } from "vite-plus/test";
import {
  codeFromFragment,
  groupedCode,
  isLoopbackHost,
  linkOrigins,
  pairingLink,
  QR_MARGIN,
  qrModules,
  qrPath,
} from "./model";

describe("the origins of a pairing link", () => {
  const tailnet = ["http://calin.tail.example:4680", "http://100.64.0.5:4680"];

  it("is the page's own in local mode", () => {
    expect(linkOrigins([], "http://127.0.0.1:4680")).toEqual(["http://127.0.0.1:4680"]);
  });

  it("puts the private origins first on loopback, which a phone cannot open", () => {
    expect(linkOrigins(tailnet, "http://127.0.0.1:4680")).toEqual([
      ...tailnet,
      "http://127.0.0.1:4680",
    ]);
  });

  it("puts the page's own first when it is a private origin", () => {
    expect(linkOrigins(tailnet, "http://100.64.0.5:4680")).toEqual([
      "http://100.64.0.5:4680",
      "http://calin.tail.example:4680",
    ]);
  });
});

describe("pairing links", () => {
  it("carry the code in the fragment, never in the path or the query", () => {
    const link = pairingLink("http://127.0.0.1:4680", "ABCD2345");
    expect(link).toBe("http://127.0.0.1:4680/pair#code=ABCD2345");
    const url = new URL(link);
    expect(url.search).toBe("");
    expect(codeFromFragment(url.hash)).toBe("ABCD2345");
  });

  it("read a code of the server's shape and ignore anything else", () => {
    expect(codeFromFragment("#code=abcd-2345")).toBe("abcd-2345");
    expect(codeFromFragment("code=ABCD2345")).toBe("ABCD2345");
    for (const hash of [
      "",
      "#",
      "#code=",
      "#other=ABCD2345",
      "#code=Call%20me",
      "#code=<b>x</b>",
    ]) {
      expect(codeFromFragment(hash), hash).toBeUndefined();
    }
    expect(codeFromFragment(`#code=${"A".repeat(17)}`)).toBeUndefined();
  });

  it("show a code in two groups of four", () => {
    expect(groupedCode("ABCD2345")).toBe("ABCD-2345");
    expect(groupedCode("ABC")).toBe("ABC");
  });

  it("know the addresses only this computer answers on", () => {
    for (const host of ["localhost", "127.0.0.1", "127.1.2.3", "[::1]", "::1"]) {
      expect(isLoopbackHost(host), host).toBe(true);
    }
    for (const host of [
      "calin.example.com",
      "app.localhost",
      "192.168.1.20",
      "10.0.0.1",
      "127.example.com",
    ]) {
      expect(isLoopbackHost(host), host).toBe(false);
    }
  });
});

describe("the QR code", () => {
  it("is a square of modules with the three finder patterns in their corners", () => {
    const modules = qrModules(pairingLink("http://127.0.0.1:4680", "ABCD2345"));
    const size = modules.length;
    // Version n is 17 + 4n modules wide.
    expect((size - 17) % 4).toBe(0);
    expect(modules.every((row) => row.length === size)).toBe(true);
    // A finder pattern: a dark 7×7 ring, a light ring inside, a dark 3×3 centre.
    const finder = (top: number, left: number) =>
      [0, 6].every((edge) => modules[top + edge]?.[left + 3] && modules[top + 3]?.[left + edge]) &&
      !modules[top + 1]?.[left + 3] &&
      modules[top + 3]?.[left + 3];
    expect(finder(0, 0)).toBe(true);
    expect(finder(0, size - 7)).toBe(true);
    expect(finder(size - 7, 0)).toBe(true);
  });

  it("draws each dark module once, inside the white border", () => {
    const modules = [
      [true, false],
      [false, true],
    ];
    expect(qrPath(modules)).toBe(
      `M${QR_MARGIN} ${QR_MARGIN}h1v1h-1zM${QR_MARGIN + 1} ${QR_MARGIN + 1}h1v1h-1z`,
    );
  });
});
