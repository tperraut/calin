import { describe, expect, it } from "vite-plus/test";
import { mount } from "../../test/render";
import ComponentsPage from "./ComponentsPage";

describe("the components page", () => {
  it("shows every component", () => {
    const text = mount(() => <ComponentsPage />).textContent;
    for (const title of [
      "Icons",
      "StateIcon",
      "IconButton",
      "Button",
      "Chip",
      "Section",
      "Tabs",
      "Card, Field, Choice",
      "Popover",
    ]) {
      expect(text).toContain(title);
    }
  });
});
