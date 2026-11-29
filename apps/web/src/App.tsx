import { useLocation, useNavigate } from "@solidjs/router";
import {
  createSignal,
  Errored,
  Loading,
  onSettled,
  Show,
  useContext,
  type ParentProps,
} from "solid-js";
import { ConnectionIndicator } from "./components/ConnectionIndicator";
import { PhoneBar, Sidebar } from "./components/Sidebar";
import { SessionEndedBar, SignInScreen } from "./components/SignIn";
import { errorMessage } from "./lib/errors";
import { Router } from "./router";
import { AppContext, type AppState } from "./state/app";
import { CommandPalette } from "./components/CommandPalette";
import { GlobalCommands } from "./components/GlobalCommands";

function Unreachable() {
  const app = useContext(AppContext);
  return (
    <div
      role="alert"
      class="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center"
    >
      <h1 class="text-xl font-semibold">Cannot reach the server</h1>
      {/* The shell can open from the service worker's cache with no network at all. */}
      <Show
        when={app.online()}
        fallback={
          <p class="max-w-sm text-sm text-muted">
            You are offline, or the server is unreachable. This page tries again as soon as the
            connection is back.
          </p>
        }
      >
        <p class="max-w-sm text-sm text-muted">
          Calin did not answer at <span class="font-mono">{location.host}</span>. Check that{" "}
          <span class="font-mono">calin serve</span> is running. This page keeps retrying on its
          own.
        </p>
      </Show>
      <button type="button" class="btn" onClick={() => app.retry()}>
        Retry now
      </button>
    </div>
  );
}

/** A newer build is installed; it waits for the user rather than changing the page under them. */
function UpdateNotice() {
  const app = useContext(AppContext);
  return (
    <div
      role="status"
      class="flex items-center justify-between gap-3 border-b border-line bg-accent-soft px-3 text-sm"
    >
      <span>A new version is ready.</span>
      <button
        type="button"
        class="flex min-h-11 items-center px-1 font-medium text-accent"
        onClick={() => app.applyUpdate()}
      >
        Reload
      </button>
    </div>
  );
}

const isAuthorized = (app: AppState): boolean => {
  const status = app.auth().status;
  return status === "local" || status === "signed_in";
};

const isDryRun = (app: AppState): boolean => {
  const health = app.health();
  return health.status === "ready" && health.health.dry_run;
};

/** Nothing loaded and no socket: there is nothing useful to show but the reason. */
const isUnreachable = (app: AppState): boolean =>
  app.auth().status === "unreachable" ||
  (isAuthorized(app) && app.health().status === "unreachable" && app.connection() !== "open");

/**
 * The frame around every route. On a phone the sessions list is the home
 * screen and steps aside for an open session, with the pages in a bar at the
 * bottom; from 1024px it is a sidebar that stays beside whatever is open.
 */
function Shell(props: ParentProps) {
  const app = useContext(AppContext);
  const location = useLocation();
  const atHome = (): boolean => location.pathname === "/";
  const authorized = (): boolean => isAuthorized(app);
  const signedOut = (): boolean => app.auth().status === "signed_out";
  // A page with unsaved text outlives the session, hidden, so the text is not lost with it.
  const [showUnsaved, setShowUnsaved] = createSignal(false);
  const keepPage = (): boolean => authorized() || (signedOut() && app.unsavedWork() !== undefined);
  const pageHidden = (): boolean => !authorized() && !showUnsaved();
  // A tapped notification, through the service worker: open its session here.
  const navigate = useNavigate();
  onSettled(() => {
    const stop = app.onNavigateRequest((path) => navigate(path));
    return () => {
      stop();
    };
  });

  return (
    // Positioned and clipped: screen-reader-only text is absolutely positioned, and
    // inside a scrolling region it would otherwise stretch the page itself.
    <div class="pt-safe px-safe pb-safe relative flex h-dvh flex-col overflow-clip bg-bg text-fg">
      <Show when={authorized()}>
        <ConnectionIndicator />
      </Show>
      <Show when={app.updateReady()}>
        <UpdateNotice />
      </Show>
      <Show when={authorized() && isDryRun(app)}>
        {/* On a desk the sidebar's footer says it. */}
        <p class="border-b border-line bg-sunken px-3 py-1 text-center text-xs text-muted lg:hidden">
          Dry run: agents are simulated
        </p>
      </Show>
      <Show when={!isUnreachable(app)} fallback={<Unreachable />}>
        <Show when={signedOut()}>
          <Show
            when={showUnsaved() && app.unsavedWork() !== undefined}
            fallback={<SignInScreen onShowUnsaved={() => setShowUnsaved(true)} />}
          >
            <SessionEndedBar />
          </Show>
        </Show>
        <Show when={keepPage()}>
          <div
            class="flex min-h-0 flex-1 flex-col lg:flex-row"
            hidden={pageHidden()}
            inert={pageHidden()}
          >
            <Sidebar />
            {/* At home on a phone the composer shares the screen with the list above it. */}
            <main
              class={[
                // `min-w-0`: a long unbreakable line in a session (code, a branch name) must
                // scroll or be cut where it is, not push the side pane out of the window.
                "flex min-h-0 min-w-0 flex-col lg:flex-1",
                // Half the phone's height: the list above must show more than a couple of sessions.
                atHome() ? "max-h-[50dvh] lg:max-h-none" : "flex-1",
              ]}
            >
              {/* A page whose code is fetched on its first visit (see router.ts) shows this meanwhile. */}
              <Loading fallback={<p class="p-3 text-sm text-muted">Loading…</p>}>
                {props.children}
              </Loading>
            </main>
          </div>
          <Show when={!pageHidden()}>
            <PhoneBar />
          </Show>
          <Show when={authorized()}>
            <GlobalCommands />
            <CommandPalette />
          </Show>
        </Show>
      </Show>
    </div>
  );
}

function Crash(props: { error: unknown }) {
  return (
    <div role="alert" class="flex h-dvh flex-col items-center justify-center gap-3 p-6 text-center">
      <h1 class="text-xl font-semibold">Something went wrong</h1>
      <p class="max-w-sm font-mono text-sm text-muted">{errorMessage(props.error)}</p>
      <button type="button" class="btn" onClick={() => location.reload()}>
        Reload
      </button>
    </div>
  );
}

export function App(props: { state: AppState }) {
  onSettled(() => props.state.start());
  return (
    <Errored fallback={(error) => <Crash error={error()} />}>
      <AppContext value={props.state}>
        <Router>{(route) => <Shell>{route.children}</Shell>}</Router>
      </AppContext>
    </Errored>
  );
}
