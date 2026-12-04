import { createSignal, flush } from "solid-js";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import type { Attachment } from "@calin/client/gen/Attachment";
import { applyEvents, emptySessionView } from "@calin/client/sessionView";
import { makeEvent } from "../test/fakes";
import { click, find, mount, unmountAll } from "../test/render";
import { SentAttachments, type SentFiles } from "./Attachments";

afterEach(unmountAll);

const shot: Attachment = { id: "A1", name: "shot.png", content_type: "image/png", size: 2048 };
const log: Attachment = {
  id: "A2",
  name: "build.log",
  content_type: "text/plain; charset=utf-8",
  size: 12,
};

describe("the files of a sent message", () => {
  it("are folded into the user's row, and a deletion marks them", () => {
    const { view } = applyEvents(emptySessionView, [
      makeEvent(1, { type: "user_message", text: "look", attachments: [shot, log] }),
      makeEvent(2, { type: "user_message", text: "older shape" }),
      makeEvent(3, { type: "attachments_deleted", attachment_ids: ["A2"] }),
    ]);
    const rows = view.transcript.flatMap((row) => (row.kind === "user" ? [row.attachments] : []));
    expect(rows).toEqual([[shot, log], []]);
    expect(view.deletedAttachments).toEqual(["A2"]);
  });

  it("show an image as a thumbnail, a file as a download, and can be deleted", async () => {
    const [deleted, setDeleted] = createSignal<string[]>([]);
    const remove = vi.fn((id: string) => {
      setDeleted((ids) => [...ids, id]);
      return Promise.resolve();
    });
    const files: SentFiles = {
      url: (id) => `/api/v1/sessions/s1/attachments/${id}`,
      deleted: (id) => deleted().includes(id),
      delete: remove,
    };
    const host = mount(() => <SentAttachments attachments={[shot, log]} files={files} />);
    const image = find<HTMLImageElement>(host, "img");
    expect([image.getAttribute("src"), image.alt]).toEqual([
      "/api/v1/sessions/s1/attachments/A1",
      "shot.png",
    ]);
    const download = find<HTMLAnchorElement>(host, "a[download]");
    expect(download.getAttribute("download")).toBe("build.log");
    expect(download.textContent).toContain("12 B");

    await click(find(host, '[aria-label="Delete build.log"]'));
    flush();
    // The first press only arms the delete.
    expect(remove).not.toHaveBeenCalled();
    await click(find(host, '[aria-label="Confirm: delete build.log from the server"]'));
    flush();
    expect(remove).toHaveBeenCalledWith("A2");
    expect(host.querySelector("a[download]")).toBeNull();
    expect(host.textContent).toContain("deleted");
  });
});
