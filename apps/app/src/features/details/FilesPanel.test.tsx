import type { Api } from "@calin/client/api/http";
import { sessionTopic } from "@calin/client/api/socket";
import {
  makeDetail,
  makeEvent,
  makeSession,
  makeSessionRepo,
} from "@calin/client/testing/fixtures";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, until } from "../../test/app";
import { find, settle } from "../../test/render";
import { worktreeLabel } from "./FilesPanel";

const repos = () => [
  makeSessionRepo("r1", { name: "api", path: "/code/api/.worktrees/export-pdf" }),
  makeSessionRepo("r2", { name: "web", path: "/code/web/.worktrees/export-pdf" }),
];

const panel = (host: HTMLElement) => find(host, 'aside[aria-label="Task details"]');

async function mountFiles(api: Partial<Api> = {}) {
  const mounted = await mountApp("/tasks/t1?panel=files", {
    sessions: [makeSession("t1", 1000, { status: "review" })],
    api: { getSession: () => Promise.resolve(makeDetail(makeSession("t1"), repos())), ...api },
  });
  await until(() => panel(mounted.host).textContent?.includes("api/.worktrees") === true);
  return mounted;
}

describe("the right panel's Files tab", () => {
  it("lists each worktree with its way into the Editor and a terminal", async () => {
    const { host } = await mountFiles();
    const worktree = find<HTMLAnchorElement>(panel(host), 'a[href^="/tasks/t1/editor"]');
    expect(worktree.textContent).toBe("api/.worktrees/export-pdf");
    expect(worktree.getAttribute("href")).toBe("/tasks/t1/editor?panel=files");
    const terminals = [
      ...panel(host).querySelectorAll('a[aria-label="Open a terminal in this worktree"]'),
    ].map((link) => link.getAttribute("href"));
    expect(terminals).toEqual([
      "/tasks/t1/terminal?panel=files&repo=api",
      "/tasks/t1/terminal?panel=files&repo=web",
    ]);
  });

  it("opens each worktree in Zed and VS Code, with their marks", async () => {
    const { host } = await mountFiles();
    const zed = find(panel(host), 'a[aria-label="Open in Zed"]');
    expect(zed.getAttribute("href")).toBe("zed://file/code/api/.worktrees/export-pdf");
    expect(find(zed, "svg").getAttribute("data-icon")).toBe("zed");
    const code = find(panel(host), 'a[aria-label="Open in VS Code"]');
    expect(code.getAttribute("href")).toBe("vscode://file/code/api/.worktrees/export-pdf");
    expect(find(code, "svg").getAttribute("data-icon")).toBe("vscode");
  });

  it("lists the files sent with the task's messages, minus the deleted ones", async () => {
    const { host, socket } = await mountFiles();
    const file = (id: string, name: string) => ({
      id,
      name,
      content_type: "application/pdf",
      size: 86_016,
    });
    socket.emit(sessionTopic("t1"), {
      op: "event",
      topic: sessionTopic("t1"),
      event: makeEvent(1, {
        type: "user_message",
        text: "",
        attachments: [file("a1", "invoice-sample.pdf"), file("a2", "old.pdf")],
      }),
    });
    socket.emit(sessionTopic("t1"), {
      op: "event",
      topic: sessionTopic("t1"),
      event: makeEvent(2, { type: "attachments_deleted", attachment_ids: ["a2"] }),
    });
    await settle();
    const attached = find(panel(host), 'section[aria-label="Attached"]');
    expect(attached.textContent).toContain("invoice-sample.pdf84 KB");
    expect(attached.textContent).not.toContain("old.pdf");
    expect(find(attached, "a").getAttribute("href")).toBe("/api/v1/sessions/t1/attachments/a1");
  });

  async function pickNotes(sendMessage: Api["sendMessage"]) {
    const uploadAttachment = vi.fn(() =>
      Promise.resolve({ id: "up1", name: "notes.txt", content_type: "text/plain", size: 3 }),
    );
    const { host } = await mountFiles({ uploadAttachment, sendMessage });
    const input = find<HTMLInputElement>(panel(host), 'input[type="file"]');
    Object.defineProperty(input, "files", { value: [new File(["abc"], "notes.txt")] });
    input.dispatchEvent(new Event("change", { bubbles: true }));
    await settle();
    return { host, uploadAttachment };
  }

  it("attaches a file by sending it to the planner", async () => {
    const sendMessage = vi.fn(() => Promise.resolve());
    const { uploadAttachment } = await pickNotes(sendMessage);
    expect(uploadAttachment).toHaveBeenCalledWith("notes.txt", expect.any(File));
    expect(sendMessage).toHaveBeenCalledWith("t1", { text: "", attachments: ["up1"] });
  });

  it("keeps a cancelled upload separate until it is sent again", async () => {
    const sendMessage = vi
      .fn<Api["sendMessage"]>()
      .mockResolvedValueOnce({ after_seq: 42 })
      .mockResolvedValueOnce(undefined);
    const { host, uploadAttachment } = await pickNotes(sendMessage);
    const click = (root: Element, label: string) =>
      [...root.querySelectorAll("button")].find((button) => button.textContent === label)!.click();
    click(find(document.body, '[role="dialog"]'), "Cancel");
    await settle();
    expect(sendMessage).toHaveBeenCalledOnce();
    expect(sendMessage).toHaveBeenCalledWith("t1", { text: "", attachments: ["up1"] });
    expect(panel(host).textContent).toContain("Not sent");
    expect(panel(host).textContent).toContain("notes.txt");
    expect(panel(host).querySelector('a[href*="/attachments/"]')).toBeNull();
    click(panel(host), "Send again");
    await settle();
    expect(uploadAttachment).toHaveBeenCalledOnce();
    expect(sendMessage).toHaveBeenCalledTimes(2);
    expect(sendMessage).toHaveBeenLastCalledWith("t1", { text: "", attachments: ["up1"] });
    expect(panel(host).textContent).not.toContain("Not sent");
  });
});

describe("worktreeLabel", () => {
  it("names a worktree from its repo, and keeps any other path whole", () => {
    expect(worktreeLabel({ name: "api", path: "/home/me/code/api/.worktrees/x" })).toBe(
      "api/.worktrees/x",
    );
    expect(worktreeLabel({ name: "notes", path: "/home/me/notes" })).toBe("/home/me/notes");
  });
});
