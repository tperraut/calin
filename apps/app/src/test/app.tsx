import type { Api } from "@calin/client/api/http";
import type { Session } from "@calin/client/gen/Session";
import { fakeApi, FakeSocket } from "@calin/client/testing/fixtures";
import { vi } from "vite-plus/test";
import { createAppData, type AppData } from "../app/data";
import { Router } from "../app/router";
import { Shell } from "../app/Shell";
import { mount, settle } from "./render";

export const DESK = 1440;
export const PHONE = 390;

/** Sizes the window, which picks the layout. Call it before mounting. */
export function setViewportWidth(width: number): void {
  // happy-dom's own handle on the window; not part of the DOM typings.
  const control = (
    window as unknown as {
      happyDOM: { setViewport(size: { width: number; height: number }): void };
    }
  ).happyDOM;
  control.setViewport({ width, height: 900 });
}

export type MountedApp = { host: HTMLElement; socket: FakeSocket; api: Api; data: AppData };

/** The whole app at `path`, on fake data: the sessions given, the routes stubbed. */
export async function mountApp(
  path: string,
  options: { sessions?: Session[]; api?: Partial<Api>; width?: number } = {},
): Promise<MountedApp> {
  setViewportWidth(options.width ?? DESK);
  window.history.replaceState(null, "", path);
  const socket = new FakeSocket();
  const api = fakeApi({
    listSessions: () => Promise.resolve(options.sessions ?? []),
    health: () =>
      Promise.resolve({
        name: "calin",
        version: "9.9.9",
        dry_run: true,
        runners: ["mock"],
        github_problem: null,
      }),
    listAutomations: () => Promise.resolve([]),
    getUsage: () =>
      Promise.resolve({
        from: 0,
        to: 0,
        by: "day",
        totals: { cost_usd: 4.12, tokens_in: 0, tokens_out: 0, sessions: 1 },
        rows: [],
      }),
    ...options.api,
  });
  const data = createAppData(api, socket);
  const host = mount(() => (
    <Router>{(props) => <Shell data={data}>{props.children}</Shell>}</Router>
  ));
  await settle();
  return { host, socket, api, data };
}

/** Waits until `ready` holds (a page that loads on demand, a request in flight). */
export async function until(ready: () => boolean): Promise<void> {
  await vi.waitFor(
    async () => {
      await settle();
      if (!ready()) throw new Error("still waiting");
    },
    { timeout: 4_000, interval: 5 },
  );
}
