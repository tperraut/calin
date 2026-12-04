import { describe, expect, it } from "vite-plus/test";
import { mount } from "../test/render";
import { App } from "./App";

describe("App", () => {
  it("renders", () => {
    expect(mount(() => <App />).textContent).toContain("Calin");
  });
});
