import { HttpError, type Api } from "@calin/client/api/http";
import { TOPIC_SESSIONS, type SocketClient } from "@calin/client/api/socket";
import type { UpdateFailure } from "@calin/client/gen/UpdateFailure";
import type { UpdatePhase } from "@calin/client/gen/UpdatePhase";
import type { UpdateStatus } from "@calin/client/gen/UpdateStatus";
import { readStored, writeStored } from "@calin/client/storage";
import { createSignal } from "solid-js";
import { messageOf } from "./errors";
import type { ToastsStore } from "./toasts";

/** How often the status is read while a dialog shows it or the page is locked. */
export const WATCH_MS = 1_000;
/** A read that has not answered after this long no longer keeps the next one waiting. */
export const READ_PATIENCE_MS = 5_000;
/** The server's five minutes for the download, then its trial and the restart. */
export const LOCK_LIMIT_MS = 7 * 60_000;
/** How long the page may take to go once it was told to reload. */
export const RELOAD_LIMIT_MS = 10_000;

/** The failure this browser was last told, so that a page opened later does not repeat it. */
const TOLD_KEY = "calin.updateFailureTold.v1";

/** Why nothing on the page can be used: Calin is being replaced. */
export type UpdateLock = {
  /** The version being installed, when it is known. */
  version: string | undefined;
  step: UpdatePhase | "reloading";
  /** It took too long: the page offers to reload. */
  overdue: boolean;
};

export type UpdatesStore = ReturnType<typeof createUpdates>;

/** `1.2.3` as the app writes it, `v1.2.3`; the version of a build that is no release as it is. */
export const versionName = (version: string): string =>
  /^\d/.test(version) ? `v${version}` : version;

/** Why this server never looks for a new version; `undefined` when it does. */
export const whyNoChecks = (status: UpdateStatus): string | undefined => {
  if (status.checks) return undefined;
  return status.version === "dev"
    ? "This Calin never looks: it is a build of your own (dev), not a release."
    : "This Calin does not look: it is a dry run.";
};

export const failureTitle = (failure: UpdateFailure, running: string): string =>
  failure.went_back
    ? `Calin ${failure.version} did not start. Version ${running} is back.`
    : `Calin was not updated to ${failure.version}. Version ${running} still runs, unchanged.`;

/**
 * Where the version that runs stands (releases and updates spec, section 6). While an update is
 * applied the page is locked. It reloads once the server answers with another version than the
 * one the page came with, and opens again when the update failed.
 */
export function createUpdates(
  api: Pick<Api, "getUpdate" | "checkForUpdate" | "applyUpdate">,
  socket: SocketClient,
  toasts: Pick<ToastsStore, "show">,
  reload: () => void = () => window.location.reload(),
) {
  const [status, setStatus] = createSignal<UpdateStatus | undefined>();
  const [lock, setLock] = createSignal<UpdateLock | undefined>();
  const [dialogOpen, setDialogOpen] = createSignal(false);

  let pageVersion: string | undefined;
  let held: UpdateLock | undefined;
  let locks = 0;
  let asking = false;
  // Reads and frames are numbered as they start: news older than what was taken is dropped.
  let news = 0;
  let taken = 0;
  let pendingSince: number | undefined;
  let watching: ReturnType<typeof setInterval> | undefined;
  let limit: ReturnType<typeof setTimeout> | undefined;

  const show = (next: UpdateLock | undefined) => {
    held = next;
    setLock(next);
  };

  const watch = () => {
    const wanted = asking || (held !== undefined && held.step !== "reloading");
    if (!wanted) {
      clearInterval(watching);
      watching = undefined;
    } else {
      watching ??= setInterval(() => {
        const waited = pendingSince === undefined ? Infinity : Date.now() - pendingSince;
        if (waited >= READ_PATIENCE_MS) void refresh();
      }, WATCH_MS);
    }
  };

  const giveUpAfter = (ms: number) => {
    clearTimeout(limit);
    limit = setTimeout(() => {
      if (held !== undefined) show({ ...held, overdue: true });
    }, ms);
  };

  const close = () => {
    asking = false;
    setDialogOpen(false);
    watch();
  };

  const hold = (step: UpdateLock["step"], version: string | undefined) => {
    if (held === undefined) {
      locks += 1;
      writeStored(TOLD_KEY, null);
      close();
      giveUpAfter(LOCK_LIMIT_MS);
    }
    show({ version: version ?? held?.version, step, overdue: held?.overdue ?? false });
    watch();
  };

  const release = () => {
    clearTimeout(limit);
    show(undefined);
    watch();
  };

  const tell = (failure: UpdateFailure, running: string) => {
    toasts.show({
      tone: "error",
      text: failureTitle(failure, running),
      lines: [failure.message],
    });
    writeStored(TOLD_KEY, failure);
  };

  const take = (next: UpdateStatus) => {
    setStatus(next);
    pageVersion ??= next.version;
    if (next.version !== pageVersion) {
      if (held?.step === "reloading") return;
      hold("reloading", next.version);
      giveUpAfter(RELOAD_LIMIT_MS);
      reload();
      return;
    }
    if (next.phase !== null) {
      hold(next.phase, next.available?.version);
      return;
    }
    const wasLocked = held !== undefined;
    if (wasLocked) {
      release();
      socket.reconnectNow();
    }
    if (next.failure === null) return;
    const told = JSON.stringify(readStored(TOLD_KEY)) === JSON.stringify(next.failure);
    if (wasLocked || !told) tell(next.failure, next.version);
  };

  /** Answers the status it took, `undefined` when newer news made it drop the server's answer. */
  const read = async (ask: () => Promise<UpdateStatus>): Promise<UpdateStatus | undefined> => {
    const mine = ++news;
    pendingSince = Date.now();
    try {
      const next = await ask();
      if (mine <= taken) return undefined;
      taken = mine;
      take(next);
      return next;
    } catch (error) {
      // The server stops at once after its last phase, whose frame may not have arrived.
      const gone = error instanceof HttpError && error.unreachable;
      if (mine === news && gone && held?.step === "installing") hold("restarting", undefined);
      throw error;
    } finally {
      if (mine === news) pendingSince = undefined;
    }
  };

  /** Reads the status again. A failed read keeps the last one. */
  const refresh = async (): Promise<void> => {
    await read(api.getUpdate).catch(() => undefined);
  };

  /** Shows the update on offer, and keeps the number of running tasks current meanwhile. */
  const openDialog = () => {
    asking = true;
    setDialogOpen(true);
    void refresh();
    watch();
  };

  const tellCheckFailed = (reason: string) =>
    toasts.show({
      tone: "error",
      text: "Calin could not look for a new version.",
      lines: [reason],
    });

  return {
    /** `undefined` until the first read. */
    status,
    /** Set while Calin is being replaced: the page must not be used. */
    lock,
    dialogOpen,
    openDialog,
    closeDialog: close,
    refresh,
    /** Looks for a new version now; rejects with the server's refusal. */
    async check(): Promise<void> {
      await read(api.checkForUpdate);
    },
    /** Looks for a new version now, then opens its dialog or says why there is none. */
    async checkAndShow(): Promise<void> {
      try {
        let found = await read(api.checkForUpdate);
        while (found === undefined) found = await read(api.getUpdate);
        if (held !== undefined) return;
        if (found.available !== null) openDialog();
        else if (found.check_error !== null) tellCheckFailed(found.check_error);
        else
          toasts.show({
            tone: "done",
            text: `Calin ${versionName(found.version)} is the latest version.`,
            lines: [],
          });
      } catch (error) {
        tellCheckFailed(messageOf(error));
      }
    },
    /** Starts the update the user confirmed and locks the page; rejects when it did not start. */
    async apply(version: string): Promise<void> {
      const before = locks;
      await api.applyUpdate(version);
      taken = ++news;
      if (locks === before) hold("downloading", version);
      await refresh();
    },
    reload,
    /** Reads and follows the server; the returned function stops. */
    start(): () => void {
      void refresh();
      // `update_changed` is not replayed: what changed while the socket was down is read again.
      const unsubscribe = socket.subscribe(TOPIC_SESSIONS, (msg) => {
        if (msg.op === "subscribed") void refresh();
        else if (msg.op === "update_changed") {
          taken = ++news;
          pendingSince = undefined;
          take(msg.update);
        }
      });
      return () => {
        unsubscribe();
        taken = ++news;
        pendingSince = undefined;
        close();
        release();
      };
    },
  };
}
