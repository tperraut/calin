import { describe, expect, it } from "vite-plus/test";
import {
  DEFAULT_USAGE_VIEW,
  href,
  parseAddress,
  taskHref,
  type Address,
  type UsageView,
} from "./address";

const read = (url: string): Address => {
  const parsed = new URL(url, "http://calin.test");
  return parseAddress(parsed.pathname, parsed.search);
};

describe("addresses", () => {
  it.each<[string, Address]>([
    ["/", { view: "inbox" }],
    ["/tasks/s1", { view: "task", task: "s1", tool: "flow", panel: "info" }],
    [
      "/tasks/s1/artifacts/view?open=c1%7C%7Cdocs%2Fa+%2B+%23%3F%26%25%7C.htm",
      { view: "artifact", task: "s1", open: "c1||docs/a + #?&%|.htm" },
    ],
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
    [
      "/github/pulls?preview=acme%2Fapi%2F412&full=1",
      { view: "github", list: "pulls", preview: "acme/api/412", full: true },
    ],
    ["/new", { view: "new" }],
    [
      "/new?text=https%3A%2F%2Fgithub.com%2Facme%2Fapi%2Fissues%2F401%0A",
      { view: "new", text: "https://github.com/acme/api/issues/401\n" },
    ],
    ["/archived", { view: "archived" }],
    ["/setup", { view: "setup" }],
    ["/search", { view: "search" }],
    ["/terminal", { view: "terminal" }],
    ["/settings", { view: "settings" }],
    ["/settings/doctor", { view: "settings", page: "doctor" }],
    [
      "/settings/agents?open=agent%2Fplugin%2Ftools%3Areviewer",
      { view: "settings", page: "agents", open: "agent/plugin/tools:reviewer" },
    ],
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

  it("keeps full size only with a preview", () => {
    expect(read("/github/pulls?full=1")).toEqual({ view: "github", list: "pulls" });
    expect(href({ view: "github", list: "pulls", full: true })).toBe("/github/pulls");
  });

  it("keeps the usage view in the query and leaves its defaults out", () => {
    const plain: Address = { view: "settings", page: "usage", usage: DEFAULT_USAGE_VIEW };
    expect(href(plain)).toBe("/settings/usage");
    expect(read("/settings/usage")).toEqual(plain);
    const view: UsageView = {
      period: "30",
      by: "session",
      measure: "tokens",
      repo: ["api", "~"],
      runner: ["claude"],
      model: [],
      role: ["coder", "tester"],
    };
    const address: Address = { view: "settings", page: "usage", usage: view };
    expect(href(address)).toBe(
      "/settings/usage?period=30&by=task&measure=tokens&repo=api%2C%7E&runner=claude&role=coder%2Ctester",
    );
    expect(read(href(address))).toEqual(address);
    // What the app does not know falls back to the default, field by field.
    expect(read("/settings/usage?period=3&by=nope&measure=x&repo=,a,")).toEqual({
      view: "settings",
      page: "usage",
      usage: { ...DEFAULT_USAGE_VIEW, repo: ["a"] },
    });
  });

  it("encodes a task id that needs it", () => {
    const address: Address = { view: "task", task: "a b/c", tool: "terminal", panel: "info" };
    expect(href(address)).toBe("/tasks/a%20b%2Fc/terminal");
    expect(read(href(address))).toEqual(address);
  });

  it.each([
    "/tasks",
    "/tasks/s1/nope",
    "/tasks/s1/ship",
    "/tasks/s1/artifacts/view",
    "/tasks/s1/artifacts/view?open=",
    "/tasks/s1/artifacts/view/extra?open=x",
    "/tasks/s1/editor/view?open=x",
    "/tasks/s1/artifacts/other?open=x",
    "/unknown/s1/artifacts/view?open=x",
    "/github/nope",
    "/settings/nope",
    "/nope",
    "/new/extra",
  ])("reads %s as unknown", (url) => {
    expect(read(url).view).toBe("unknown");
  });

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
    expect(taskHref("s1", "terminal", here)).toBe("/tasks/s1/terminal?panel=files");
    expect(taskHref("s2", "flow", here)).toBe("/tasks/s2");
  });

  it("opens the Changes tool with the right panel on its Changes tab", () => {
    const here: Address = { view: "task", task: "s1", tool: "flow", panel: "files" };
    expect(taskHref("s1", "changes", here)).toBe("/tasks/s1/changes?panel=changes");
    expect(taskHref("s2", "changes")).toBe("/tasks/s2/changes?panel=changes");
  });

  it("keeps a pull request or an issue open over a task in the address", () => {
    const pull: Address = {
      view: "task",
      task: "s1",
      tool: "flow",
      panel: "info",
      pull: "acme/api/412",
    };
    expect(href(pull)).toBe("/tasks/s1?pull=acme%2Fapi%2F412");
    expect(read(href(pull))).toEqual(pull);
    const issue: Address = {
      view: "task",
      task: "s1",
      tool: "changes",
      panel: "agents",
      issue: "acme/api/7",
    };
    expect(href(issue)).toBe("/tasks/s1/changes?panel=agents&issue=acme%2Fapi%2F7");
    expect(read(href(issue))).toEqual(issue);
  });

  it("keeps the open file and the worktree in the address", () => {
    const file: Address = {
      view: "task",
      task: "s1",
      tool: "changes",
      panel: "changes",
      file: "api/src/main.rs",
    };
    expect(href(file)).toBe("/tasks/s1/changes?panel=changes&file=api%2Fsrc%2Fmain.rs");
    expect(read(href(file))).toEqual(file);
    const shell: Address = {
      view: "task",
      task: "s1",
      tool: "terminal",
      panel: "info",
      repo: "web",
    };
    expect(read(href(shell))).toEqual(shell);
  });
});
