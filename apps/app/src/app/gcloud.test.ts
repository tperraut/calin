import type { GcloudLogin } from "@calin/client/gen/GcloudLogin";
import type { GcloudStatus } from "@calin/client/gen/GcloudStatus";
import { fakeApi } from "@calin/client/testing/fixtures";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { settle } from "../test/render";
import {
  createGcloud,
  GCLOUD_REFRESH_MS,
  GCLOUD_WAITING_REFRESH_MS,
  isGoogleLoginUrl,
  isThisMachine,
} from "./gcloud";
import { createToasts } from "./toasts";

const URL = "https://accounts.google.com/o/oauth2/auth?x=1";

const status = (patch: Partial<GcloudStatus> = {}): GcloudStatus => ({
  installed: true,
  account: null,
  signed_in: false,
  login: null,
  ...patch,
});
const login = (patch: Partial<GcloudLogin> = {}): GcloudLogin => ({
  state: "waiting",
  url: null,
  needs_code: false,
  problem: null,
  ...patch,
});

afterEach(() => vi.useRealTimers());

describe("where the page is", () => {
  it("is this machine on loopback names only", () => {
    for (const host of ["localhost", "127.0.0.1", "[::1]"]) expect(isThisMachine(host)).toBe(true);
    for (const host of ["calin.example.com", "100.64.0.5", "localhost.evil.test"]) {
      expect(isThisMachine(host)).toBe(false);
    }
  });

  it("opens only Google's sign-in pages", () => {
    expect(isGoogleLoginUrl(URL)).toBe(true);
    expect(isGoogleLoginUrl("https://accounts.google.com.evil.test/")).toBe(false);
    expect(isGoogleLoginUrl("http://accounts.google.com/")).toBe(false);
    expect(isGoogleLoginUrl("javascript:alert(1)")).toBe(false);
    expect(isGoogleLoginUrl(null)).toBe(false);
  });
});

describe("the Google Cloud store", () => {
  it("loads at once, then every minute, and every 2 seconds while a sign-in waits", async () => {
    vi.useFakeTimers();
    let answer = status();
    const getGcloud = vi.fn(() => Promise.resolve(answer));
    const store = createGcloud(fakeApi({ getGcloud }), createToasts());
    const stop = store.start();
    await vi.advanceTimersByTimeAsync(0);
    expect(store.status()).toEqual(status());
    await vi.advanceTimersByTimeAsync(GCLOUD_REFRESH_MS);
    expect(getGcloud).toHaveBeenCalledTimes(2);

    answer = status({ login: login() });
    await vi.advanceTimersByTimeAsync(GCLOUD_REFRESH_MS);
    expect(store.waiting()).toBe(true);
    await vi.advanceTimersByTimeAsync(GCLOUD_WAITING_REFRESH_MS * 3);
    expect(getGcloud).toHaveBeenCalledTimes(6);
    stop();
    await vi.advanceTimersByTimeAsync(GCLOUD_REFRESH_MS * 2);
    expect(getGcloud).toHaveBeenCalledTimes(6);
  });

  it("starts a sign-in as local on this machine's address, remote otherwise", async () => {
    for (const [remote, expected] of [
      [false, false],
      [true, true],
    ]) {
      const startGcloudLogin = vi.fn(() => Promise.resolve(status({ login: login() })));
      const store = createGcloud(fakeApi({ startGcloudLogin }), createToasts(), {
        remote: () => remote,
      });
      await store.signIn();
      expect(startGcloudLogin).toHaveBeenCalledWith({ remote: expected });
      expect(store.waiting()).toBe(true);
    }
  });

  it("announces the account once a waiting sign-in ends signed in", async () => {
    const toasts = createToasts();
    const onSignedIn = vi.fn();
    let answer = status({ login: login() });
    const store = createGcloud(fakeApi({ getGcloud: () => Promise.resolve(answer) }), toasts, {
      onSignedIn,
    });
    await store.refresh();
    expect(toasts.list()).toEqual([]);
    answer = status({ account: "dev@example.com", signed_in: true });
    await store.refresh();
    expect(toasts.list().map(({ tone, text, lines }) => ({ tone, text, lines }))).toEqual([
      { tone: "done", text: "Signed in to Google Cloud as dev@example.com", lines: [] },
    ]);
    expect(onSignedIn).toHaveBeenCalledTimes(1);
    await store.refresh();
    expect(toasts.list()).toHaveLength(1);
  });

  it("shows the problem of a failed sign-in once, and clears it on the server", async () => {
    const toasts = createToasts();
    const cancelGcloudLogin = vi.fn(() => Promise.resolve(status()));
    let answer = status({ login: login() });
    const store = createGcloud(
      fakeApi({ getGcloud: () => Promise.resolve(answer), cancelGcloudLogin }),
      toasts,
    );
    await store.refresh();
    answer = status({ login: login({ state: "failed", problem: "ERROR: boom" }) });
    await store.refresh();
    await settle();
    expect(toasts.list().map(({ tone, text, lines }) => ({ tone, text, lines }))).toEqual([
      { tone: "error", text: "Google Cloud sign-in failed", lines: ["ERROR: boom"] },
    ]);
    expect(cancelGcloudLogin).toHaveBeenCalledTimes(1);
    expect(store.waiting()).toBe(false);
    await store.refresh();
    expect(toasts.list()).toHaveLength(1);
  });

  it("says nothing when the user cancels, and shows a refusal of the server", async () => {
    const toasts = createToasts();
    const store = createGcloud(
      fakeApi({
        getGcloud: () => Promise.resolve(status({ login: login() })),
        cancelGcloudLogin: () => Promise.resolve(status({ account: "a@b.c", signed_in: true })),
        sendGcloudLoginCode: () => Promise.reject(new Error("the code must be one word")),
      }),
      toasts,
    );
    await store.refresh();
    await store.cancel();
    expect(toasts.list()).toEqual([]);
    await store.sendCode("two words");
    expect(toasts.list().map(({ tone, lines }) => ({ tone, lines }))).toEqual([
      { tone: "error", lines: ["the code must be one word"] },
    ]);
  });

  it("opens Google's page once for a remote sign-in, and never another address", async () => {
    const open = vi.fn();
    let answer = status({ login: login({ url: URL, needs_code: true }) });
    const store = createGcloud(
      fakeApi({ getGcloud: () => Promise.resolve(answer) }),
      createToasts(),
      {
        open,
      },
    );
    await store.refresh();
    await store.refresh();
    expect(open).toHaveBeenCalledTimes(1);
    expect(open).toHaveBeenCalledWith(URL, "_blank", "noopener");

    answer = status({ login: login({ url: "https://evil.example/", needs_code: true }) });
    await store.refresh();
    expect(open).toHaveBeenCalledTimes(1);
  });

  it("does not open a page for a sign-in on this machine", async () => {
    const open = vi.fn();
    const store = createGcloud(
      fakeApi({ getGcloud: () => Promise.resolve(status({ login: login({ url: URL }) })) }),
      createToasts(),
      { open },
    );
    await store.refresh();
    expect(open).not.toHaveBeenCalled();
  });
});
