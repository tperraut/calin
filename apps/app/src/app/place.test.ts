import { describe, expect, it } from "vite-plus/test";
import { parseAddress } from "./address";
import { isBare, placeOf, restoredAddress } from "./place";

const task = (path: string) => {
  const [pathname, search = ""] = path.split("?");
  const address = parseAddress(pathname, search === "" ? "" : `?${search}`);
  if (address.view !== "task") throw new Error("not a task address");
  return address;
};

describe("a task's place", () => {
  it("is bare only when nothing was chosen in it", () => {
    expect(isBare(task("/tasks/s1"))).toBe(true);
    expect(isBare(task("/tasks/s1/changes"))).toBe(false);
    expect(isBare(task("/tasks/s1?agent=a2"))).toBe(false);
    expect(isBare(task("/tasks/s1?panel=files"))).toBe(false);
  });

  it("comes back as the address that was kept", () => {
    const kept = placeOf(task("/tasks/s1/editor?file=web%2Fa.ts&panel=files"));
    expect(restoredAddress("s1", kept)).toBe("/tasks/s1/editor?panel=files&file=web%2Fa.ts");
  });

  it("is dropped when it is another task's, bare, garbage or missing", () => {
    expect(restoredAddress("s2", "/tasks/s1/changes")).toBeUndefined();
    expect(restoredAddress("s1", "/tasks/s1")).toBeUndefined();
    expect(restoredAddress("s1", "https://evil.example/x")).toBeUndefined();
    expect(restoredAddress("s1", undefined)).toBeUndefined();
  });

  it("is dropped when it names the removed Ship tool, so the task opens on its flow", () => {
    expect(restoredAddress("s1", "/tasks/s1/ship")).toBeUndefined();
    expect(restoredAddress("s1", "/tasks/s1/ship?panel=files")).toBeUndefined();
  });
});
