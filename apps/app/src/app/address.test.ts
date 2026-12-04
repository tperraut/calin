import { describe, expect, it } from "vite-plus/test";
import { href, parseAddress, taskHref, type Address } from "./address";

const read = (url: string): Address => {
  const parsed = new URL(url, "http://calin.test");
  return parseAddress(parsed.pathname, parsed.search);
};

describe("addresses", () => {
  it.each<[string, Address]>([
    ["/", { view: "inbox" }],
    ["/tasks/s1", { view: "task", task: "s1", tool: "flow", panel: "info" }],
    [
      "/tasks/s1/changes?panel=files",
      { view: "task", task: "s1", tool: "changes", panel: "files" },
    ],
    [
      "/tasks/s1?agent=a7&panel=agents",
      { view: "task", task: "s1", tool: "flow", agent: "a7", panel: "agents" },
    ],
    ["/github/pulls", { view: "github", list: "pulls" }],
    [
      "/github/issues?preview=acme%2Fapi%2F401",
      { view: "github", list: "issues", preview: "acme/api/401" },
    ],
    ["/new", { view: "new" }],
    ["/archived", { view: "archived" }],
    ["/setup", { view: "setup" }],
    ["/search", { view: "search" }],
    ["/settings", { view: "settings" }],
    ["/settings/doctor", { view: "settings", page: "doctor" }],
    ["/dev/components", { view: "components" }],
  ])("reads %s and writes it back the same", (url, address) => {
    expect(read(url)).toEqual(address);
    expect(read(href(address))).toEqual(address);
  });

  it("leaves defaults out, so a view has one address", () => {
    expect(href({ view: "task", task: "s1", tool: "flow", panel: "info" })).toBe("/tasks/s1");
    expect(href({ view: "github", list: "pulls", preview: "acme/api/412" })).toBe(
      "/github/pulls?preview=acme%2Fapi%2F412",
    );
  });

  it("encodes a task id that needs it", () => {
    const address: Address = { view: "task", task: "a b/c", tool: "ship", panel: "info" };
    expect(href(address)).toBe("/tasks/a%20b%2Fc/ship");
    expect(read(href(address))).toEqual(address);
  });

  it.each(["/tasks", "/tasks/s1/nope", "/github/nope", "/settings/nope", "/nope", "/new/extra"])(
    "reads %s as unknown",
    (url) => {
      expect(read(url).view).toBe("unknown");
    },
  );

  it("reads an unknown panel as the default one", () => {
    expect(read("/tasks/s1?panel=nope")).toEqual({
      view: "task",
      task: "s1",
      tool: "flow",
      panel: "info",
    });
  });

  it("keeps the panel and agent when moving inside one task", () => {
    const here: Address = { view: "task", task: "s1", tool: "flow", agent: "a7", panel: "files" };
    expect(taskHref("s1", "flow", here)).toBe("/tasks/s1?agent=a7&panel=files");
    expect(taskHref("s1", "changes", here)).toBe("/tasks/s1/changes?panel=files");
    expect(taskHref("s2", "flow", here)).toBe("/tasks/s2");
  });
});
