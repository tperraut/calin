import type { Api } from "@calin/client/api/http";
import type { GcloudStatus } from "@calin/client/gen/GcloudStatus";
import { createSignal } from "solid-js";
import { messageOf } from "./errors";
import type { ToastsStore } from "./toasts";

/** How often the status is read, and how often while a sign-in waits for the user. */
export const GCLOUD_REFRESH_MS = 60_000;
export const GCLOUD_WAITING_REFRESH_MS = 2_000;

/** The only page a sign-in link may open: the server checks it too. */
export const isGoogleLoginUrl = (url: string | null): url is string =>
  url?.startsWith("https://accounts.google.com/") === true;

/** The page is on the machine that runs the server: `gcloud` can open its own browser. */
export const isThisMachine = (hostname: string = location.hostname): boolean =>
  ["localhost", "127.0.0.1", "[::1]"].includes(hostname);

export type GcloudStore = ReturnType<typeof createGcloud>;

type GcloudApi = Pick<
  Api,
  "getGcloud" | "startGcloudLogin" | "sendGcloudLoginCode" | "cancelGcloudLogin"
>;

type Options = {
  /** The browser is not on the server's machine; decided from the address by default. */
  remote?: () => boolean;
  open?: (url: string, target: string, features: string) => unknown;
  /** A sign-in that was waiting ended signed in. */
  onSignedIn?: () => void;
};

/** Whether `gcloud` is signed in on the server, and the sign-in the user started from here. */
export function createGcloud(api: GcloudApi, toasts: ToastsStore, options: Options = {}) {
  const [status, setStatus] = createSignal<GcloudStatus | undefined>();
  const remote = options.remote ?? (() => !isThisMachine());
  const open = options.open ?? ((url, target, features) => window.open(url, target, features));
  let timer: ReturnType<typeof setTimeout> | undefined;
  let stopped = true;
  let opened: string | undefined;
  // A signal set in this tick still reads its old value: decisions read the latest answer here.
  let latest: GcloudStatus | undefined;

  const waiting = () => status()?.login?.state === "waiting";
  const failure = (lines: string[]) =>
    toasts.show({ tone: "error", text: "Google Cloud sign-in failed", lines });

  const schedule = () => {
    clearTimeout(timer);
    if (stopped) return;
    timer = setTimeout(
      () => void refresh(),
      latest?.login?.state === "waiting" ? GCLOUD_WAITING_REFRESH_MS : GCLOUD_REFRESH_MS,
    );
  };

  /** `quiet`: the user ended the sign-in, so there is nothing to announce. */
  const apply = (next: GcloudStatus, quiet = false) => {
    const was = latest?.login?.state === "waiting";
    latest = next;
    setStatus(next);
    const login = next.login;
    if (login === null) opened = undefined;
    else if (login.state === "waiting" && login.needs_code && isGoogleLoginUrl(login.url)) {
      // The user is on another machine, so `gcloud` cannot open the page: try it here, once.
      if (opened !== login.url) {
        opened = login.url;
        open(login.url, "_blank", "noopener");
      }
    }
    if (!was || quiet) return;
    if (login === null && next.signed_in) {
      toasts.show({
        tone: "done",
        text: `Signed in to Google Cloud as ${next.account ?? "your account"}`,
        lines: [],
      });
      options.onSignedIn?.();
    } else if (login?.state === "failed") {
      failure([login.problem ?? "gcloud stopped without a message."]);
      void api.cancelGcloudLogin().then(
        (cleared) => apply(cleared, true),
        () => undefined,
      );
    }
  };

  const refresh = (): Promise<void> =>
    api.getGcloud().then((next) => {
      apply(next);
      schedule();
    }, schedule);

  /** Runs a call that changes the sign-in, and shows what came back or why it failed. */
  const change = (call: () => Promise<GcloudStatus>, quiet = false): Promise<void> =>
    call().then(
      (next) => {
        apply(next, quiet);
        schedule();
      },
      (error: unknown) => failure([messageOf(error)]),
    );

  return {
    /** `undefined` until the first read. */
    status,
    waiting,
    refresh,
    signIn: () => change(() => api.startGcloudLogin({ remote: remote() })),
    sendCode: (code: string) => change(() => api.sendGcloudLoginCode({ code })),
    cancel: () => change(() => api.cancelGcloudLogin(), true),
    /** Reads now, then every minute, and every 2 seconds while a sign-in waits. */
    start(): () => void {
      stopped = false;
      void refresh();
      return () => {
        stopped = true;
        clearTimeout(timer);
      };
    },
  };
}
