import { HttpError } from "@calin/client/api/http";
import { fakeApi, localMe, makeBrowserStatus, signedOut } from "@calin/client/testing/fixtures";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../test/app";
import { createAuth } from "./auth";

const publicMe = { mode: "public" as const, identity: "alice@example.com", device_token: false };

const signInButton = (host: HTMLElement) =>
  [...host.querySelectorAll("button")].find((button) => button.textContent === "Sign in");

describe("createAuth", () => {
  it("is local, or signed in as the identity the server names", async () => {
    const local = createAuth(fakeApi());
    local.start();
    await until(() => local.state().status !== "checking");
    expect(local.state()).toEqual({ status: "local" });

    const remote = createAuth(fakeApi({ me: () => Promise.resolve(publicMe) }));
    remote.start();
    await until(() => remote.state().status !== "checking");
    expect(remote.state()).toEqual({ status: "signed_in", identity: "alice@example.com" });
  });

  it("is signed out on a 401 from any route, and says the session ended only if it was signed in", async () => {
    const stranger = createAuth(fakeApi({ me: () => Promise.reject(signedOut()) }));
    stranger.start();
    await until(() => stranger.state().status !== "checking");
    expect(stranger.state()).toEqual({ status: "signed_out", ended: false });

    const api = fakeApi({
      me: () => Promise.resolve(publicMe),
      listSessions: () => Promise.reject(signedOut()),
    });
    const ending = createAuth(api);
    ending.start();
    await until(() => ending.state().status === "signed_in");
    await api.listSessions().catch(() => undefined);
    expect(ending.state()).toEqual({ status: "signed_out", ended: true });
  });

  it("is unpaired when a private origin refuses it, and local once it paired", async () => {
    let paired = false;
    const api = fakeApi({
      me: () =>
        paired ? Promise.resolve(localMe) : Promise.reject(new HttpError(403, "not paired", true)),
      getBrowser: () => Promise.resolve(makeBrowserStatus({ paired, private_origin: true })),
    });
    const auth = createAuth(api);
    auth.start();
    await until(() => auth.state().status !== "checking");
    expect(auth.state()).toEqual({ status: "unpaired" });
    paired = true;
    auth.paired();
    await until(() => auth.state().status === "local");

    // A 403 on loopback is not this: the app shows its own failures.
    const loopback = createAuth(
      fakeApi({
        me: () => Promise.reject(new HttpError(403, "no", true)),
        getBrowser: () => Promise.resolve(makeBrowserStatus({ paired: false })),
      }),
    );
    loopback.start();
    await until(() => loopback.state().status !== "checking");
    expect(loopback.state()).toEqual({ status: "unknown" });
  });

  it("leaves the server's other failures to the app", async () => {
    const auth = createAuth(fakeApi({ me: () => Promise.reject(new HttpError(0, "down", false)) }));
    auth.start();
    await until(() => auth.state().status !== "checking");
    expect(auth.state()).toEqual({ status: "unknown" });
  });

  it("signs in through the server, back to this very address", () => {
    const leave = vi.fn();
    window.history.replaceState(null, "", "/tasks/s1/changes?file=web%2Fa.ts");
    createAuth(fakeApi(), leave).signIn();
    expect(leave).toHaveBeenCalledWith(
      "/auth/login?next=%2Ftasks%2Fs1%2Fchanges%3Ffile%3Dweb%252Fa.ts",
    );
  });
});

describe("the sign-in screen", () => {
  it("never shows in local mode", async () => {
    const { host } = await mountApp("/", { api: { me: () => Promise.resolve(localMe) } });
    expect(signInButton(host)).toBeUndefined();
    expect(host.querySelector("header")).not.toBeNull();
  });

  it("replaces the app while nobody is signed in", async () => {
    const { host } = await mountApp("/settings", {
      api: { me: () => Promise.reject(signedOut()) },
      width: PHONE,
    });
    await until(() => signInButton(host) !== undefined);
    expect(host.textContent).toContain("Sign in to reach the agents on this server.");
    expect(host.querySelector("header")).toBeNull();
  });

  it("names who is signed in on the settings menu, and Sign out leads back to it", async () => {
    const logout = vi.fn(() => Promise.resolve());
    const { host } = await mountApp("/settings", {
      api: { me: () => Promise.resolve(publicMe), logout },
      width: PHONE,
    });
    await until(() => host.querySelector('section[aria-label="Account"]') !== null);
    const account = host.querySelector<HTMLElement>('section[aria-label="Account"]');
    expect(account?.textContent).toContain("Signed in as alice@example.com");
    const out = [...(account?.querySelectorAll("button") ?? [])].find(
      (button) => button.textContent === "Sign out",
    );
    out?.click();
    await until(() => signInButton(host) !== undefined);
    expect(logout).toHaveBeenCalledOnce();
    expect(host.textContent).toContain("Sign in to reach the agents on this server.");
  });

  it("has no account section in local mode", async () => {
    const { host } = await mountApp("/settings", { width: PHONE });
    await until(() => host.textContent?.includes("Behaviour") === true);
    expect(host.querySelector('section[aria-label="Account"]')).toBeNull();
  });
});
