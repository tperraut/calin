import type { CatalogEntry } from "@calin/client/gen/CatalogEntry";
import { deferred, makeSession } from "@calin/client/testing/fixtures";
import { makeGraph, makeTeamMember } from "@calin/client/testing/orchestration";
import { flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, until } from "../../test/app";
import { find, settle, unmountAll } from "../../test/render";

const session = makeSession("s1", 1000, { title: "Ship it", status: "running" });
const team = [makeTeamMember("s1", { agent_id: "a1", name: "Ship it", role: "planner" })];
const catalog: CatalogEntry[] = [
  { kind: "skill", name: "review", description: "Review the diff", source: "user", path: null },
  { kind: "command", name: "init", description: "Write a CLAUDE.md", source: "user", path: null },
  {
    kind: "skill",
    name: "security-review",
    description: "Check for holes",
    source: "user",
    path: null,
  },
  { kind: "agent", name: "reviewer", description: "An agent", source: "user", path: null },
];
const api = (listCatalog = () => Promise.resolve(catalog)) => ({
  getGraph: () => Promise.resolve(makeGraph()),
  getTeam: () => Promise.resolve(team),
  listCatalog,
});

const box = (host: HTMLElement) => find<HTMLTextAreaElement>(host, "textarea");
const type = (element: HTMLTextAreaElement, text: string) => {
  element.value = text;
  element.setSelectionRange(text.length, text.length);
  element.dispatchEvent(new Event("input", { bubbles: true }));
  flush();
};
const press = (element: HTMLElement, key: string) => {
  const event = new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true });
  element.dispatchEvent(event);
  flush();
  return event;
};
const names = (host: HTMLElement) =>
  [...host.querySelectorAll('[role="option"] .font-code')].map((one) => one.textContent);

async function chat(listCatalog?: () => Promise<CatalogEntry[]>) {
  const app = await mountApp("/tasks/s1?agent=a1", { sessions: [session], api: api(listCatalog) });
  await until(() => app.host.querySelector("textarea") !== null);
  return app;
}

describe("skill completion in chat and New task", () => {
  it.each(["/new", "/tasks/s1?agent=a1"])(
    "completes inline on %s and dismisses only the current query",
    async (path) => {
      const { host } = await mountApp(path, { sessions: [session], api: api() });
      await until(() => host.querySelector("textarea") !== null);
      const field = box(host);
      type(field, "Use:$");
      await until(() => names(host).length > 0);
      expect(names(host)).toEqual(["$review", "$security-review"]);
      press(field, "Escape");
      expect(names(host)).toEqual([]);
      expect(field.value).toBe("Use:$");
      type(field, "Use:$re");
      expect(names(host)).toEqual([]);
      type(field, "Use:$re then /in");
      expect(names(host)).toEqual(["/init"]);
      press(field, "Tab");
      expect(field.value).toBe("Use:$re then /init ");
    },
  );

  it("hides suggestions on blur without changing the New task draft", async () => {
    const { host } = await mountApp("/new", { api: api() });
    const field = box(host);
    field.focus();
    type(field, "Use $rev");
    await until(() => names(host).length > 0);
    field.blur();
    flush();
    expect(names(host)).toEqual([]);
    expect(field.value).toBe("Use $rev");
  });

  it("keeps a dismissed query closed when the catalog arrives late", async () => {
    const pending = deferred<CatalogEntry[]>();
    const { host } = await chat(() => pending.promise);
    type(box(host), "$");
    press(box(host), "Escape");
    pending.resolve(catalog);
    await settle();
    expect(names(host)).toEqual([]);
    type(box(host), "$/in");
    expect(names(host)).toEqual(["/init"]);
  });

  it("completes at the caret and keeps the text after it", async () => {
    const { host } = await chat();
    const field = box(host);
    type(field, "Try $revhere");
    field.setSelectionRange(8, 8);
    field.click();
    await until(() => names(host).length > 0);
    press(field, "Enter");
    await until(() => field.selectionStart === 12);
    expect(field.value).toBe("Try $review here");
  });

  it("opens on /, lists skills and commands (not agents) and narrows as the word grows", async () => {
    const { host } = await chat();
    expect(host.querySelector('[role="listbox"]')).toBeNull();
    type(box(host), "/");
    await until(() => host.querySelector('[role="listbox"]') !== null);
    expect(names(host)).toEqual(["/init", "/review", "/security-review"]);
    expect(host.textContent).toContain("Review the diff");
    type(box(host), "/rev");
    expect(names(host)).toEqual(["/review", "/security-review"]);
    type(box(host), "/zzz");
    expect(host.querySelector('[role="listbox"]')).toBeNull();
  });

  it("is a combobox that names the active option", async () => {
    const { host } = await chat();
    type(box(host), "/");
    await until(() => host.querySelector('[role="listbox"]') !== null);
    const field = box(host);
    expect(field.getAttribute("role")).toBe("combobox");
    expect(field.getAttribute("aria-expanded")).toBe("true");
    expect(field.getAttribute("aria-controls")).toBe(find(host, '[role="listbox"]').id);
    const active = () => document.getElementById(field.getAttribute("aria-activedescendant") ?? "");
    expect(active()?.textContent).toContain("/init");
    press(field, "ArrowDown");
    expect(active()?.textContent).toContain("/review");
    expect(active()?.getAttribute("aria-selected")).toBe("true");
    press(field, "ArrowUp");
    press(field, "ArrowUp");
    expect(active()?.textContent).toContain("/security-review");
  });

  it("completes with Enter or Tab, and closes with Escape", async () => {
    const { host } = await chat();
    type(box(host), "/rev");
    await until(() => host.querySelector('[role="listbox"]') !== null);
    expect(press(box(host), "Enter").defaultPrevented).toBe(true);
    expect(box(host).value).toBe("/review ");
    expect(host.querySelector('[role="listbox"]')).toBeNull();

    type(box(host), "/s");
    expect(press(box(host), "Tab").defaultPrevented).toBe(true);
    expect(box(host).value).toBe("/security-review ");

    type(box(host), "/i");
    expect(host.querySelector('[role="listbox"]')).not.toBeNull();
    press(box(host), "Escape");
    expect(host.querySelector('[role="listbox"]')).toBeNull();
    expect(box(host).value).toBe("/i");
  });

  it("completes with a click", async () => {
    const { host } = await chat();
    type(box(host), "/in");
    await until(() => host.querySelector('[role="option"]') !== null);
    find(host, '[role="option"]').click();
    flush();
    expect(box(host).value).toBe("/init ");
  });

  it("leaves Enter alone while closed or without a match", async () => {
    const { host } = await chat();
    type(box(host), "hello");
    expect(press(box(host), "Enter").defaultPrevented).toBe(false);
    type(box(host), "see /rev");
    await until(() => names(host).length > 0);
    press(box(host), "Escape");
    expect(press(box(host), "Enter").defaultPrevented).toBe(false);
    type(box(host), "/zzz");
    expect(press(box(host), "Enter").defaultPrevented).toBe(false);
  });

  it("shows nothing, and no error, when the catalog is empty or cannot be read", async () => {
    const empty = await chat(() => Promise.resolve([]));
    type(box(empty.host), "/");
    await until(() => true);
    expect(empty.host.querySelector('[role="listbox"]')).toBeNull();
    unmountAll();
    const failing = await chat(() => Promise.reject(new Error("down")));
    type(box(failing.host), "/");
    await until(() => true);
    expect(failing.host.querySelector('[role="listbox"]')).toBeNull();
    expect(failing.host.textContent).not.toContain("down");
  });

  it("reads the catalog once", async () => {
    const listCatalog = vi.fn(() => Promise.resolve(catalog));
    const { host } = await chat(listCatalog);
    type(box(host), "/");
    await until(() => host.querySelector('[role="listbox"]') !== null);
    type(box(host), "");
    type(box(host), "/r");
    expect(listCatalog).toHaveBeenCalledTimes(1);
  });
});

describe("the draft of the chat box", () => {
  it("is kept when the user leaves and comes back, and cleared once sent", async () => {
    const sendMessage = vi.fn(() => Promise.resolve());
    const first = await mountApp("/tasks/s1?agent=a1", {
      sessions: [session],
      api: { ...api(), sendMessage },
    });
    await until(() => first.host.querySelector("textarea") !== null);
    type(box(first.host), "Remember to add a test");
    unmountAll();

    const back = await mountApp("/tasks/s1?agent=a1", {
      sessions: [session],
      api: { ...api(), sendMessage },
    });
    await until(() => back.host.querySelector("textarea") !== null);
    expect(box(back.host).value).toBe("Remember to add a test");
    find<HTMLButtonElement>(back.host, '[aria-label="Send"]').click();
    await until(() => sendMessage.mock.calls.length === 1);
    await until(() => box(back.host).value === "");
    expect(back.data.ui.draft("chat:a1")).toBe("");
  });
});

describe("a message to an archived task", () => {
  const archived = makeSession("s1", 1000, { title: "Ship it", status: "done", archived: true });
  const sendTo = async (setArchived: () => Promise<void>) => {
    const calls: string[] = [];
    const sendMessage = vi.fn(() => {
      calls.push("send");
      return Promise.resolve();
    });
    const unarchive = vi.fn((...args: [string, boolean]) => {
      calls.push(`archived=${String(args[1])}`);
      return setArchived();
    });
    const app = await mountApp("/tasks/s1?agent=a1", {
      sessions: [archived],
      api: { ...api(), sendMessage, setArchived: unarchive },
    });
    await until(() => app.host.querySelector("textarea") !== null);
    type(box(app.host), "One more thing");
    find<HTMLButtonElement>(app.host, '[aria-label="Send"]').click();
    return { ...app, calls, unarchive };
  };

  it("unarchives the task first, then sends", async () => {
    const { host, calls, unarchive } = await sendTo(() => Promise.resolve());
    await until(() => calls.length === 2);
    expect(calls).toEqual(["archived=false", "send"]);
    expect(unarchive).toHaveBeenCalledWith("s1", false);
    await until(() => box(host).value === "");
  });

  it("sends nothing and keeps the draft when the task cannot be unarchived", async () => {
    const { host, calls } = await sendTo(() => Promise.reject(new Error("not paired")));
    await until(() => host.textContent?.includes("Not sent: not paired") === true);
    expect(calls).toEqual(["archived=false"]);
    expect(box(host).value).toBe("One more thing");
  });
});
