import type { Api } from "@calin/client/api/http";
import { sessionTopic } from "@calin/client/api/socket";
import type { Attachment } from "@calin/client/gen/Attachment";
import { makeEvent, makeSession } from "@calin/client/testing/fixtures";
import { makeGraph, makeTeamMember } from "@calin/client/testing/orchestration";
import { createRoot, createSignal } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../../test/app";
import { find, settle } from "../../test/render";
import { createFollowUp } from "./FollowUp";

const session = makeSession("s1", 1000, { title: "Ship it", status: "running" });
const team = [makeTeamMember("s1", { agent_id: "a1", name: "Ship it", role: "planner" })];

const staged = (id: string, name: string, type = "text/plain"): Attachment => ({
  id,
  name,
  content_type: type,
  size: 2048,
});

async function chat(api: Partial<Api> = {}, width?: number) {
  const app = await mountApp("/tasks/s1?agent=a1", {
    sessions: [session],
    width,
    api: {
      getGraph: () => Promise.resolve(makeGraph()),
      getTeam: () => Promise.resolve(team),
      ...api,
    },
  });
  await until(() => app.host.querySelector("textarea") !== null);
  return app;
}
const send = (host: HTMLElement) => find(host, '[aria-label="Send"]');
const picker = (host: HTMLElement) => find<HTMLInputElement>(host, 'input[type="file"]');
const pick = (host: HTMLElement, files: File[]) => {
  Object.defineProperty(picker(host), "files", { value: files, configurable: true });
  picker(host).dispatchEvent(new Event("change", { bubbles: true }));
};
const chips = (host: HTMLElement) => host.querySelector('[aria-label="Attached files"]');
const type = (host: HTMLElement, text: string) => {
  const box = find<HTMLTextAreaElement>(host, "textarea");
  box.value = text;
  box.dispatchEvent(new Event("input", { bubbles: true }));
};
const enabled = (host: HTMLElement) => send(host).getAttribute("aria-disabled") !== "true";

function pendingChoice() {
  const sendMessage = vi.fn(() => Promise.resolve({ after_seq: 42 }));
  return createRoot((dispose) => {
    const [task, navigate] = createSignal("s1");
    return { ...createFollowUp({ sendMessage }, task), sendMessage, dispose, navigate };
  });
}

describe("files in the message box of a task", () => {
  it("cancels the open choice when browser navigation changes the task", async () => {
    const { send, sendMessage, dispose, navigate } = pendingChoice();
    await settle();
    const sent = send("s1", { text: "Continue" });
    await settle();
    navigate("s2");
    await settle();
    expect(await sent).toBe(false);
    expect(sendMessage).toHaveBeenCalledOnce();
    dispose();
  });

  it("ignores an offer that arrives after leaving the task", async () => {
    const { send, sendMessage, dispose } = pendingChoice();
    const sent = send("s1", { text: "Continue" });
    dispose();
    expect(await sent).toBe(false);
    expect(await send("s1", { text: "Late upload" })).toBe(false);
    expect(sendMessage).toHaveBeenCalledOnce();
  });

  it("keeps the first choice pending until the user leaves", async () => {
    const { send, sendMessage, dispose } = pendingChoice();
    const first = send("s1", { text: "Continue" });
    await settle();
    const second = send("s1", { text: "Try again" });
    await settle();
    dispose();
    expect(await Promise.all([first, second])).toEqual([false, false]);
    expect(sendMessage).toHaveBeenCalledOnce();
  });

  it("keeps the draft and files on cancel, then sends one confirmed choice", async () => {
    const sendMessage = vi
      .fn<Api["sendMessage"]>()
      .mockResolvedValueOnce({ after_seq: 42 })
      .mockResolvedValueOnce({ after_seq: 42 })
      .mockResolvedValueOnce(undefined);
    const uploadAttachment = vi.fn(() => Promise.resolve(staged("up1", "notes.txt")));
    const { host } = await chat({ sendMessage, uploadAttachment }, PHONE);
    pick(host, [new File(["abc"], "notes.txt")]);
    type(host, "Check this");
    await until(() => enabled(host));
    const dialog = () =>
      document.querySelector('[role="dialog"][aria-label="Start a fresh conversation?"]');
    const choose = (name: string) =>
      [...document.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')]
        .find((button) => button.textContent === name)!
        .click();
    expect(dialog()).toBeNull();
    send(host).click();
    await until(() => dialog() !== null);
    choose("Cancel");
    await until(() => dialog() === null && enabled(host));
    expect(find<HTMLTextAreaElement>(host, "textarea").value).toBe("Check this");
    expect(chips(host)?.textContent).toContain("notes.txt");
    send(host).click();
    await until(() => dialog() !== null);
    choose("Start fresh");
    await until(() => chips(host) === null);
    expect(sendMessage).toHaveBeenCalledTimes(3);
    expect(sendMessage).toHaveBeenLastCalledWith("s1", {
      text: "Check this",
      attachments: ["up1"],
      idle: { fresh: 42 },
    });
    expect(uploadAttachment).toHaveBeenCalledOnce();
  });

  it("sends a staged file with its message, then clears the chips", async () => {
    const uploadAttachment = vi.fn(() => Promise.resolve(staged("up1", "notes.txt")));
    const sendMessage = vi.fn(() => Promise.resolve());
    const { host } = await chat({ uploadAttachment, sendMessage });
    pick(host, [new File(["abc"], "notes.txt")]);
    await until(() => chips(host)?.textContent?.includes("notes.txt") === true);
    expect(chips(host)!.textContent).toContain("2 KB");
    type(host, "See this");
    await until(() => enabled(host));
    send(host).click();
    await until(() => sendMessage.mock.calls.length === 1);
    expect(sendMessage).toHaveBeenCalledWith("s1", { text: "See this", attachments: ["up1"] });
    await until(() => chips(host) === null);
  });

  it("sends files with no text", async () => {
    const uploadAttachment = vi.fn(() => Promise.resolve(staged("up1", "notes.txt")));
    const sendMessage = vi.fn(() => Promise.resolve());
    const { host } = await chat({ uploadAttachment, sendMessage });
    expect(enabled(host)).toBe(false);
    pick(host, [new File(["abc"], "notes.txt")]);
    await until(() => enabled(host));
    send(host).click();
    await until(() => sendMessage.mock.calls.length === 1);
    expect(sendMessage).toHaveBeenCalledWith("s1", { text: "", attachments: ["up1"] });
  });

  it("stages a pasted image, and a paste of plain text stays a paste of text", async () => {
    const uploadAttachment = vi.fn(() => Promise.resolve(staged("up2", "image.png", "image/png")));
    const { host } = await chat({ uploadAttachment });
    const box = find<HTMLTextAreaElement>(host, "textarea");
    const text = new Event("paste", { bubbles: true, cancelable: true });
    Object.defineProperty(text, "clipboardData", { value: { files: [] } });
    box.dispatchEvent(text);
    expect(uploadAttachment).not.toHaveBeenCalled();
    expect(text.defaultPrevented).toBe(false);
    const shot = new File(["png"], "image.png", { type: "image/png" });
    const paste = new Event("paste", { bubbles: true, cancelable: true });
    Object.defineProperty(paste, "clipboardData", { value: { files: [shot] } });
    box.dispatchEvent(paste);
    await until(() => chips(host)?.textContent?.includes("image.png") === true);
    expect(uploadAttachment).toHaveBeenCalledWith("image.png", shot);
  });

  it("stages a file dropped on the box", async () => {
    const uploadAttachment = vi.fn(() => Promise.resolve(staged("up3", "log.txt")));
    const { host } = await chat({ uploadAttachment });
    const drop = new Event("drop", { bubbles: true, cancelable: true });
    Object.defineProperty(drop, "dataTransfer", { value: { files: [new File(["x"], "log.txt")] } });
    find(host, '[data-part="composer"]').dispatchEvent(drop);
    await until(() => chips(host)?.textContent?.includes("log.txt") === true);
  });

  it("says which file failed, and keeps the others", async () => {
    const uploadAttachment = vi.fn((name: string) =>
      name === "bad.exe"
        ? Promise.reject(new Error("only text, images and PDF are accepted"))
        : Promise.resolve(staged("up1", name)),
    );
    const sendMessage = vi.fn(() => Promise.resolve());
    const { host } = await chat({ uploadAttachment, sendMessage });
    pick(host, [new File(["a"], "ok.txt"), new File(["b"], "bad.exe")]);
    await until(() => chips(host)?.textContent?.includes("bad.exe") === true);
    expect(chips(host)!.textContent).toContain("only text, images and PDF are accepted");
    expect(chips(host)!.textContent).toContain("ok.txt");
    await until(() => enabled(host));
    send(host).click();
    await until(() => sendMessage.mock.calls.length === 1);
    expect(sendMessage).toHaveBeenCalledWith("s1", { text: "", attachments: ["up1"] });
  });

  it("holds Send while a file is still going up", async () => {
    let finish: (file: Attachment) => void = () => undefined;
    const uploadAttachment = vi.fn(() => new Promise<Attachment>((done) => (finish = done)));
    const { host } = await chat({ uploadAttachment });
    type(host, "hello");
    pick(host, [new File(["a"], "slow.txt")]);
    await until(() => chips(host)?.textContent?.includes("slow.txt") === true);
    expect(enabled(host)).toBe(false);
    finish(staged("up1", "slow.txt"));
    await until(() => enabled(host));
  });

  it("removing a chip unstages the file on the server", async () => {
    const uploadAttachment = vi.fn(() => Promise.resolve(staged("up1", "notes.txt")));
    const forgetAttachment = vi.fn(() => Promise.resolve());
    const { host } = await chat({ uploadAttachment, forgetAttachment });
    pick(host, [new File(["abc"], "notes.txt")]);
    await until(() => chips(host)?.textContent?.includes("notes.txt") === true);
    find(host, '[aria-label="Remove notes.txt"]').click();
    await settle();
    expect(forgetAttachment).toHaveBeenCalledWith("up1");
    await until(() => chips(host) === null);
  });

  it("keeps the files when the send fails", async () => {
    const uploadAttachment = vi.fn(() => Promise.resolve(staged("up1", "notes.txt")));
    const sendMessage = vi.fn(() => Promise.reject(new Error("nope")));
    const { host } = await chat({ uploadAttachment, sendMessage });
    pick(host, [new File(["abc"], "notes.txt")]);
    await until(() => enabled(host));
    send(host).click();
    await until(() => host.textContent?.includes("Not sent") === true);
    expect(chips(host)!.textContent).toContain("notes.txt");
  });

  it("has a paperclip on a phone that is a 44 px target", async () => {
    const { host } = await chat({}, PHONE);
    const clip = find(host, '[aria-label="Attach a file"]');
    expect(clip.className).toContain("min-h-11");
    expect(clip.className).toContain("min-w-11");
  });

  it("has no paperclip where the agent cannot be written to", async () => {
    const { host } = await mountApp("/tasks/s1?agent=sub1", {
      sessions: [session],
      api: { getGraph: () => Promise.resolve(makeGraph()), getTeam: () => Promise.resolve(team) },
    });
    await until(() => (host.textContent ?? "").includes("cannot be written to"));
    expect(host.querySelector('[aria-label="Attach a file"]')).toBeNull();
    expect(host.querySelector('input[type="file"]')).toBeNull();
  });
});

describe("the attachments of a message in the conversation", () => {
  it("lists each file with a link that opens it, and a thumbnail for an image", async () => {
    const { host, socket } = await chat();
    const topic = sessionTopic("s1");
    await until(() => socket.subscriberCount(topic) > 0);
    socket.emit(topic, { op: "subscribed", topic, head_seq: 1 });
    socket.emit(topic, {
      op: "event",
      topic,
      event: makeEvent(1, {
        type: "user_message",
        text: "Look",
        attachments: [
          staged("i1", "shot.png", "image/png"),
          staged("f1", "spec.pdf", "application/pdf"),
        ],
      }),
    });
    await until(() => host.querySelector('[data-part="attachments"]') !== null);
    const list = find(host, '[data-part="attachments"]');
    const links = [...list.querySelectorAll("a")];
    expect(links.map((link) => link.getAttribute("href"))).toEqual([
      "/api/v1/sessions/s1/attachments/i1",
      "/api/v1/sessions/s1/attachments/f1",
    ]);
    expect(list.querySelectorAll("img")).toHaveLength(1);
    expect(find(list, "img").getAttribute("src")).toBe("/api/v1/sessions/s1/attachments/i1");
    expect(list.textContent).toContain("spec.pdf");
  });
});
