import type { TerminalHandlers, TerminalRequest } from "@calin/client/api/terminal";
import { makeDetail, makeSession, makeSessionRepo } from "@calin/client/testing/fixtures";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../../test/app";
import { find, settle } from "../../test/render";
import { endWords } from "./Shell";

// One record per shell the tool opened; the test plays the server's side.
const opened: { request: TerminalRequest; handlers: TerminalHandlers; closed: boolean }[] = [];

vi.mock("@calin/client/api/terminal", () => ({
  createTerminalOpener: () => (request: TerminalRequest, handlers: TerminalHandlers) => {
    const shell = { request, handlers, closed: false };
    opened.push(shell);
    return {
      write: () => undefined,
      resize: () => undefined,
      close: () => {
        shell.closed = true;
      },
    };
  },
}));

// xterm measures glyphs to lay out, which happy-dom cannot.
vi.mock("./xterm", () => ({
  createTerminalView: () => ({
    write: () => undefined,
    fit: () => ({ cols: 100, rows: 30 }),
    focus: () => undefined,
    dispose: () => undefined,
  }),
}));

const detail = () =>
  makeDetail(makeSession("t1"), [
    makeSessionRepo("r1", { name: "api", primary: true }),
    makeSessionRepo("r2", { name: "web" }),
  ]);

const button = (host: HTMLElement, name: string) =>
  [...host.querySelectorAll<HTMLButtonElement>("main button")].find(
    (element) => element.textContent === name,
  ) as HTMLButtonElement;

async function mountTerminal(url = "/tasks/t1/terminal", width?: number) {
  opened.length = 0;
  const mounted = await mountApp(url, {
    sessions: [makeSession("t1")],
    width,
    api: { getSession: () => Promise.resolve(detail()) },
  });
  await until(() => opened.length > 0);
  return mounted;
}

describe("the Terminal tool", () => {
  it("starts a shell in the primary worktree, saying so at once", async () => {
    const { host } = await mountTerminal();
    expect(opened[0].request).toEqual({
      sessionId: "t1",
      sessionRepoId: "r1",
      cols: 100,
      rows: 30,
    });
    expect(find(host, "main").textContent).toContain("Starting a shell…");
    opened[0].handlers.onOpen?.();
    await settle();
    expect(find(host, "main").textContent).not.toContain("Starting a shell…");
    expect(button(host, "api").getAttribute("aria-pressed")).toBe("true");
  });

  it("chooses the worktree with its buttons, in the address, keeping the first shell", async () => {
    const { host } = await mountTerminal();
    button(host, "web").click();
    await until(() => opened.length === 2);
    expect(window.location.search).toBe("?repo=web");
    expect(opened[1].request.sessionRepoId).toBe("r2");
    expect(opened[0].closed).toBe(false);
  });

  it("opens another shell in the same worktree, and closes it", async () => {
    const { host } = await mountTerminal("/tasks/t1/terminal?repo=web");
    expect(opened[0].request.sessionRepoId).toBe("r2");
    button(host, "+ New terminal").click();
    await until(() => opened.length === 2);
    expect(button(host, "Terminal 2").getAttribute("aria-pressed")).toBe("true");
    find(host, 'button[aria-label="Close terminal 2"]').click();
    await settle();
    expect(opened[1].closed).toBe(true);
    expect(button(host, "Terminal 1")).toBeUndefined();
  });

  it("says how a shell ended, and starts it again", async () => {
    const { host } = await mountTerminal();
    opened[0].handlers.onEnd({ kind: "exit", code: 2 });
    await settle();
    expect(find(host, "main").textContent).toContain("The shell ended with code 2.");
    button(host, "Start again").click();
    await until(() => opened.length === 2);
  });

  it("works on a phone", async () => {
    const { host } = await mountTerminal("/tasks/t1/terminal", PHONE);
    expect(button(host, "web")).toBeDefined();
  });
});

describe("endWords", () => {
  it("says why a shell is over", () => {
    expect(endWords({ kind: "exit", code: 0 })).toBe("The shell ended.");
    expect(endWords({ kind: "error", message: "no shell" })).toBe(
      "The shell could not start: no shell",
    );
    expect(endWords({ kind: "lost", opened: false })).toBe("Could not reach the shell.");
  });
});
