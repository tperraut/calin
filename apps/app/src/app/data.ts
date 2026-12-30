import type { Api } from "@calin/client/api/http";
import { pairIfFirst } from "@calin/client/api/pairing";
import type { SocketClient } from "@calin/client/api/socket";
import type { Health } from "@calin/client/gen/Health";
import { createContext, createSignal, untrack, type Accessor } from "solid-js";
import { createStaging, type Staging } from "../features/attach/staging";
import { doctorOf } from "../features/settings/doctor";
import { createAuth, type Auth } from "./auth";
import { createGcloud, type GcloudStore } from "./gcloud";
import { createMemory, type MemoryStore } from "./memory";
import { createSessions, type SessionsStore } from "./sessions";
import { createToasts, type ToastsStore } from "./toasts";
import { createUiStore, type UiStore } from "./ui";
import { createUpdates, type UpdatesStore } from "./updates";
import { createUsage, type UsageStore } from "./usage";

/** What every screen reads: the server's data and this browser's screen state. */
export type AppData = {
  api: Api;
  /** The event socket: a screen subscribes to a session's topic through it. */
  socket: SocketClient;
  sessions: SessionsStore;
  usage: UsageStore;
  /** The memory Calin uses and the use of its machine. */
  memory: MemoryStore;
  /** New versions of Calin, and the update being applied. */
  updates: UpdatesStore;
  ui: UiStore;
  /** The files of the task being written: an upload goes on while the user is on another screen. */
  newTaskFiles: Staging;
  toasts: ToastsStore;
  /** Whether `gcloud` is signed in on the server, and signing in to it. */
  gcloud: GcloudStore;
  /** Local mode, or who is signed in (public mode); the shell starts it. */
  auth: Auth;
  /** The server's name, version and mode, once read. */
  health: Accessor<Health | undefined>;
  /** How many scheduled tasks (automations) exist, once read. */
  scheduled: Accessor<number | undefined>;
  /** The Scheduled tasks page read the list again: the count follows it. */
  setScheduled: (count: number) => void;
  /** Starts reading and following the server; the returned function stops. */
  start(): () => void;
};

export const AppDataContext = createContext<AppData>();

export function createAppData(api: Api, socket: SocketClient): AppData {
  const sessions = createSessions(api, socket);
  const usage = createUsage(api);
  const memoryStore = createMemory(api);
  const toasts = createToasts();
  const updates = createUpdates(api, socket, toasts);
  const ui = createUiStore();
  // Doctor shows the account at once, not at its next check.
  const gcloud = createGcloud(api, toasts, { onSignedIn: () => void doctorOf(api).run() });
  const [health, setHealth] = createSignal<Health | undefined>();
  const [scheduled, setScheduled] = createSignal<number | undefined>();
  return {
    api,
    socket,
    sessions,
    usage,
    memory: memoryStore,
    updates,
    ui,
    newTaskFiles: createStaging(api, {
      files: untrack(() => ui.newTask().files),
      save: ui.setNewTaskFiles,
    }),
    toasts,
    gcloud,
    auth: createAuth(api),
    health,
    scheduled,
    setScheduled,
    start() {
      api.health().then(setHealth, () => undefined);
      api.listAutomations().then(
        (automations) => setScheduled(automations.length),
        () => undefined,
      );
      // The socket offers this browser's pairing key, which the first pairing gives (spec 7.1).
      void pairIfFirst(api).then((paired) => {
        if (paired) socket.reconnectNow();
      });
      const stopSessions = sessions.start();
      const stopUsage = usage.start();
      const stopMemory = memoryStore.start();
      const stopGcloud = gcloud.start();
      const stopUpdates = updates.start();
      return () => {
        stopSessions();
        stopUsage();
        stopMemory();
        stopGcloud();
        stopUpdates();
        socket.close();
      };
    },
  };
}
