import { flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import type { Attachment } from "@calin/client/gen/Attachment";
import { deferred } from "../test/fakes";
import {
  AttachmentTray,
  MAX_FILE_BYTES,
  pastedFiles,
  refusal,
  sizeWords,
  type Picked,
} from "./attachments";

const MB = 1024 * 1024;

const picked = (size: number, state: Picked["state"] = "ready"): Picked => ({
  key: 0,
  name: "f",
  size,
  state,
});

describe("sizeWords", () => {
  it("reads as a person reads a size", () => {
    expect([sizeWords(12), sizeWords(2048), sizeWords(1500), sizeWords(3 * MB)]).toEqual([
      "12 B",
      "2 KB",
      "2 KB",
      "3.0 MB",
    ]);
  });
});

describe("refusal", () => {
  it("refuses empty and oversized files, the eleventh file and a heavy message", () => {
    expect(refusal(0, [])).toBe("The file is empty.");
    expect(refusal(MAX_FILE_BYTES + 1, [])).toBe("Larger than 20 MB.");
    expect(refusal(MAX_FILE_BYTES, [])).toBeUndefined();
    const ten = Array.from({ length: 10 }, () => picked(1));
    expect(refusal(1, ten)).toBe("A message carries at most 10 files.");
    // Refused files do not count.
    expect(refusal(1, [...ten.slice(1), picked(1, "failed")])).toBeUndefined();
    expect(refusal(11 * MB, [picked(20 * MB), picked(20 * MB)])).toMatch(/at most 50 MB/);
  });
});

describe("pastedFiles", () => {
  const transfer = (files: File[], types: string[]) =>
    ({ files, types }) as unknown as DataTransfer;

  it("takes pasted files unless text came with them", () => {
    const shot = new File(["x"], "image.png", { type: "image/png" });
    expect(pastedFiles(transfer([shot], ["Files"]))).toEqual([shot]);
    expect(pastedFiles(transfer([shot], ["text/plain", "Files"]))).toEqual([]);
    expect(pastedFiles(transfer([], ["text/plain"]))).toEqual([]);
    expect(pastedFiles(null)).toEqual([]);
  });
});

describe("AttachmentTray", () => {
  it("forgets on the server a file removed while it was still uploading", async () => {
    const upload = deferred<Attachment>();
    const forget = vi.fn(() => Promise.resolve());
    const tray = new AttachmentTray({ upload: () => upload.promise, forget });
    tray.add([new File(["abc"], "a.txt")]);
    flush();
    expect(tray.uploading()).toBe(true);
    tray.remove(tray.items()[0].key);
    flush();
    upload.resolve({ id: "A", name: "a.txt", content_type: "text/plain", size: 3 });
    await upload.promise;
    await Promise.resolve();
    flush();
    expect(forget).toHaveBeenCalledWith("A");
    expect(tray.ids()).toEqual([]);
  });
});
