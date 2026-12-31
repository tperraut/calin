import { HttpError, type Api } from "@calin/client/api/http";
import { TOPIC_SESSIONS } from "@calin/client/api/socket";
import type { AvailableUpdate } from "@calin/client/gen/AvailableUpdate";
import type { UpdateStatus } from "@calin/client/gen/UpdateStatus";
import { deferred, FakeSocket, makeUpdateStatus } from "@calin/client/testing/fixtures";
import { flush } from "solid-js";
import { afterEach, beforeEach, describe, expect, it, vi } from "vite-plus/test";
import {
  createUpdates,
  LOCK_LIMIT_MS,
  READ_PATIENCE_MS,
  RELOAD_LIMIT_MS,
  versionName,
  WATCH_MS,
} from "./updates";

const available: AvailableUpdate = {
  version: "1.1.0",
  notes: "Better.",
  url: "https://github.com/tperraut/calin/releases/tag/v1.1.0",
  manual: null,
};
const offered = (patch: Partial<UpdateStatus> = {}) => makeUpdateStatus({ available, ...patch });
const failure = { version: "1.1.0", message: "broken on purpose", went_back: true };

beforeEach(() => void vi.useFakeTimers());
afterEach(() => void vi.useRealTimers());

async function setup(patch: Partial<Api> = {}) {
  let answer: () => Promise<UpdateStatus> = () => Promise.resolve(offered());
  const getUpdate = vi.fn(() => answer());
  const socket = new FakeSocket();
  const show = vi.fn();
  const reload = vi.fn();
  const api = {
    getUpdate,
    checkForUpdate: vi.fn(() => answer()),
    applyUpdate: vi.fn(() => Promise.resolve()),
    ...patch,
  };
  const updates = createUpdates(api, socket, { show }, reload);
  const pass = async (ms: number) => {
    await vi.advanceTimersByTimeAsync(ms);
    flush();
  };
  const frame = (update: UpdateStatus) => {
    socket.emit(TOPIC_SESSIONS, { op: "update_changed", update });
    flush();
  };
  const answers = (next: UpdateStatus) => (answer = () => Promise.resolve(next));
  const unreachable = () =>
    (answer = () => Promise.reject(new HttpError(0, "Cannot reach the server", false)));
  const stop = updates.start();
  await pass(0);
  return { api, getUpdate, updates, socket, show, reload, pass, frame, answers, unreachable, stop };
}

it("writes a release with a v and any other build as it is", () => {
  expect([versionName("1.2.3"), versionName("dev")]).toEqual(["v1.2.3", "dev"]);
});

describe("while an update is applied", () => {
  it("locks from the download on, and reloads once when another version answers", async () => {
    const { updates, frame, answers, unreachable, pass, reload } = await setup();
    expect(updates.lock()).toBeUndefined();
    frame(offered({ phase: "downloading" }));
    expect(updates.lock()).toEqual({ version: "1.1.0", step: "downloading", overdue: false });
    frame(offered({ phase: "installing" }));
    unreachable();
    await pass(WATCH_MS);
    expect(updates.lock()?.step).toBe("restarting");
    await pass(20 * WATCH_MS);
    expect(reload).not.toHaveBeenCalled();
    answers(makeUpdateStatus({ version: "1.1.0" }));
    await pass(WATCH_MS);
    expect(updates.lock()).toEqual({ version: "1.1.0", step: "reloading", overdue: false });
    await pass(5 * WATCH_MS);
    expect(reload).toHaveBeenCalledOnce();
  });

  it("reloads although every answer takes longer than the next read waits", async () => {
    const { frame, getUpdate, pass, reload } = await setup();
    frame(offered({ phase: "installing" }));
    getUpdate.mockImplementation(async () => {
      await new Promise((resolve) => setTimeout(resolve, READ_PATIENCE_MS + WATCH_MS));
      return makeUpdateStatus({ version: "1.1.0" });
    });
    await pass(4 * READ_PATIENCE_MS);
    expect(reload).toHaveBeenCalledOnce();
  });

  it("locks a page that opens or connects again during the update", async () => {
    const { updates, answers, socket, pass } = await setup();
    answers(offered({ phase: "installing" }));
    socket.emit(TOPIC_SESSIONS, { op: "subscribed", topic: TOPIC_SESSIONS, head_seq: 0 });
    await pass(0);
    expect(updates.lock()?.step).toBe("installing");
  });

  it("reloads a page that was away during the whole update", async () => {
    const { answers, socket, pass, reload } = await setup();
    answers(makeUpdateStatus({ version: "1.1.0" }));
    socket.emit(TOPIC_SESSIONS, { op: "subscribed", topic: TOPIC_SESSIONS, head_seq: 0 });
    await pass(0);
    expect(reload).toHaveBeenCalledOnce();
  });

  it("opens the page again and says why when the previous version is back", async () => {
    const { updates, frame, answers, unreachable, pass, show, reload, socket } = await setup();
    frame(offered({ phase: "restarting" }));
    unreachable();
    await pass(3 * WATCH_MS);
    answers(makeUpdateStatus({ failure }));
    await pass(WATCH_MS);
    expect(updates.lock()).toBeUndefined();
    expect(reload).not.toHaveBeenCalled();
    expect(socket.reconnects).toBe(1);
    await updates.refresh();
    expect(show.mock.calls).toEqual([
      [
        {
          tone: "error",
          text: "Calin 1.1.0 did not start. Version 1.0.0 is back.",
          lines: ["broken on purpose"],
        },
      ],
    ]);
  });

  it("says that nothing changed when the download failed, each time it does", async () => {
    const { frame, show } = await setup();
    const failed = offered({ failure: { ...failure, went_back: false } });
    for (let time = 0; time < 2; time += 1) {
      frame(offered({ phase: "downloading" }));
      frame(failed);
    }
    expect(show).toHaveBeenCalledTimes(2);
    expect(show.mock.calls[0]?.[0]).toMatchObject({
      text: "Calin was not updated to 1.1.0. Version 1.0.0 still runs, unchanged.",
    });
  });

  it("offers to reload after the time limit, and still ends by itself", async () => {
    const { updates, frame, answers, unreachable, pass, reload } = await setup();
    frame(offered({ phase: "restarting" }));
    unreachable();
    await pass(LOCK_LIMIT_MS - 1);
    expect(updates.lock()?.overdue).toBe(false);
    await pass(1);
    expect(updates.lock()).toEqual({ version: "1.1.0", step: "restarting", overdue: true });
    answers(makeUpdateStatus({ version: "1.1.0" }));
    await pass(WATCH_MS);
    expect(reload).toHaveBeenCalledOnce();
  });

  it("offers to reload when the page did not go", async () => {
    const { updates, frame, pass } = await setup();
    frame(makeUpdateStatus({ version: "1.1.0" }));
    expect(updates.lock()?.overdue).toBe(false);
    await pass(RELOAD_LIMIT_MS);
    expect(updates.lock()?.overdue).toBe(true);
  });

  it("asks again when a read hangs, and drops what an older read answers late", async () => {
    const { getUpdate, updates, frame, answers, pass } = await setup();
    const hung = deferred<UpdateStatus>();
    frame(offered({ phase: "downloading" }));
    getUpdate.mockImplementationOnce(() => hung.promise);
    answers(offered({ phase: "installing" }));
    await pass(WATCH_MS);
    const before = getUpdate.mock.calls.length;
    await pass(READ_PATIENCE_MS - WATCH_MS);
    expect(getUpdate).toHaveBeenCalledTimes(before);
    await pass(WATCH_MS);
    expect(updates.lock()?.step).toBe("installing");
    hung.resolve(offered());
    await pass(0);
    expect(updates.lock()?.step).toBe("installing");
  });
});

describe("the failure of an update this page did not see", () => {
  it("is told once in a browser", async () => {
    const first = await setup({ getUpdate: () => Promise.resolve(makeUpdateStatus({ failure })) });
    expect(first.show).toHaveBeenCalledOnce();
    first.stop();
    const later = await setup({ getUpdate: () => Promise.resolve(makeUpdateStatus({ failure })) });
    expect(later.show).not.toHaveBeenCalled();
  });
});

describe("applying", () => {
  it("stays locked when a read from before the update was accepted answers late", async () => {
    const { updates, getUpdate, pass } = await setup({ applyUpdate: () => accepted.promise });
    const accepted = deferred<void>();
    const late = deferred<UpdateStatus>();
    void updates.apply("1.1.0");
    getUpdate.mockImplementation(() => late.promise);
    void updates.refresh();
    getUpdate.mockImplementation(() => new Promise(() => undefined));
    accepted.resolve();
    await pass(0);
    late.resolve(offered());
    await pass(0);
    expect(updates.lock()?.step).toBe("downloading");
  });

  it("locks as soon as the server accepted, before any frame", async () => {
    const reading = deferred<UpdateStatus>();
    const { api, getUpdate, updates } = await setup();
    updates.openDialog();
    getUpdate.mockImplementation(() => reading.promise);
    void updates.apply("1.1.0");
    await vi.advanceTimersByTimeAsync(0);
    flush();
    expect(api.applyUpdate).toHaveBeenCalledWith("1.1.0");
    expect(updates.lock()).toEqual({ version: "1.1.0", step: "downloading", overdue: false });
    expect(updates.dialogOpen()).toBe(false);
  });

  it("does not lock again when the update failed before the answer arrived", async () => {
    const accepted = deferred<void>();
    const { updates, frame, answers, pass, show } = await setup({
      applyUpdate: () => accepted.promise,
    });
    const failed = offered({ failure });
    void updates.apply("1.1.0");
    frame(offered({ phase: "downloading" }));
    frame(failed);
    answers(failed);
    accepted.resolve();
    await pass(0);
    expect(updates.lock()).toBeUndefined();
    expect(show).toHaveBeenCalledOnce();
  });

  it("does not lock when the server refused", async () => {
    const refused = new HttpError(409, "an update is already running", true);
    const { updates } = await setup({ applyUpdate: () => Promise.reject(refused) });
    await expect(updates.apply("1.1.0")).rejects.toBe(refused);
    flush();
    expect(updates.lock()).toBeUndefined();
  });
});

it("keeps the running tasks current while the dialog is open, and only then", async () => {
  const { getUpdate, updates, answers, pass } = await setup();
  answers(offered({ running_tasks: 2 }));
  updates.openDialog();
  await pass(0);
  expect(updates.status()?.running_tasks).toBe(2);
  answers(offered({ running_tasks: 1 }));
  await pass(WATCH_MS);
  expect(updates.status()?.running_tasks).toBe(1);
  updates.closeDialog();
  const before = getUpdate.mock.calls.length;
  await pass(5 * WATCH_MS);
  expect(getUpdate).toHaveBeenCalledTimes(before);
});

it("stops with the page's frame", async () => {
  const { getUpdate, updates, frame, pass, stop } = await setup();
  frame(offered({ phase: "downloading" }));
  stop();
  flush();
  expect(updates.lock()).toBeUndefined();
  const before = getUpdate.mock.calls.length;
  await pass(LOCK_LIMIT_MS);
  expect(getUpdate).toHaveBeenCalledTimes(before);
});

describe("a look whose answer arrives after newer news", () => {
  const upToDate = makeUpdateStatus();
  const looking = async (before: UpdateStatus, newer: UpdateStatus, late: UpdateStatus) => {
    const check = deferred<UpdateStatus>();
    const app = await setup({ checkForUpdate: () => check.promise });
    app.frame(before);
    const done = app.updates.checkAndShow();
    app.answers(newer);
    app.frame(newer);
    check.resolve(late);
    await done;
    await app.pass(0);
    return app;
  };

  it("opens the dialog of an update announced meanwhile", async () => {
    const { updates, show } = await looking(upToDate, offered(), upToDate);
    expect(updates.dialogOpen()).toBe(true);
    expect(show).not.toHaveBeenCalled();
  });

  it("opens no dialog for an update withdrawn meanwhile, and reads nothing more", async () => {
    const { updates, show, getUpdate, pass } = await looking(upToDate, upToDate, offered());
    expect(updates.dialogOpen()).toBe(false);
    expect(show).toHaveBeenCalledExactlyOnceWith({
      tone: "done",
      text: "Calin v1.0.0 is the latest version.",
      lines: [],
    });
    const before = getUpdate.mock.calls.length;
    await pass(5 * WATCH_MS);
    expect(getUpdate).toHaveBeenCalledTimes(before);
  });

  it("opens the dialog when the server announced what the look found first", async () => {
    const { updates, show } = await looking(upToDate, offered(), offered());
    expect(updates.dialogOpen()).toBe(true);
    expect(show).not.toHaveBeenCalled();
  });

  it("opens the dialog when a status read before the find overtook the answer", async () => {
    const check = deferred<UpdateStatus>();
    const { updates, answers, pass, show } = await setup({ checkForUpdate: () => check.promise });
    answers(upToDate);
    const done = updates.checkAndShow();
    await updates.refresh();
    answers(offered());
    check.resolve(offered());
    await done;
    await pass(0);
    expect(updates.dialogOpen()).toBe(true);
    expect(show).not.toHaveBeenCalled();
  });
});
