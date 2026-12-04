import { describe, expect, it } from "vite-plus/test";
import { socketProtocols } from "./frames";

describe("socket subprotocols", () => {
  it("carry this browser's key once it is paired, and nothing before", () => {
    expect(socketProtocols("k-1_x")).toEqual(["calin", "calin-browser-key.k-1_x"]);
    expect(socketProtocols(undefined)).toEqual([]);
  });
});
