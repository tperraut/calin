import { useLocation } from "@solidjs/router";
import type { JSX } from "@solidjs/web";
import {
  createMemo,
  createSignal,
  createUniqueId,
  For,
  Match,
  onSettled,
  Show,
  Switch,
  useContext,
} from "solid-js";
import { loadSidebar, saveSidebar } from "../lib/prefs";
import { createMediaQuery, WIDE_QUERY } from "../lib/media";
import { themeChoices, themeState } from "../lib/theme";
import { windowSummary } from "../lib/usage";
import { sessionIdFromPath } from "../panels/registry";
import { AppContext } from "../state/app";
import { closestToFull } from "../state/limits";
import {
  clampSidebarWidth,
  nextThemeChoice,
  SIDEBAR_DEFAULT,
  SIDEBAR_MAX,
  SIDEBAR_MIN,
} from "../state/sidebar";
import { HomeSummary, summaryParts } from "./HomeSummary";
import { Icon, type IconName } from "./Icon";
import { ResizeEdge } from "./ResizeEdge";
import { SessionList, SessionSortControl } from "./SessionList";
import {
  chooseSessionSort,
  chooseSessionsTab,
  sessionSort,
  sessionsTab,
} from "../state/sessionSort";
import { countArchived, listedSessions, type SessionsTab } from "../state/sessionsList";
import { PanelTabs, tabId, tabPanelId, type Tab } from "./PanelTabs";
import { AccountControls } from "./SignIn";
import { onCommand, titleWithKey } from "../state/shortcuts";

type Page = { href: string; label: string; icon: IconName; here: (path: string) => boolean };

/** The app's pages besides the sessions, in the order the sidebar and the phone's bar list them. */
const pages: readonly Page[] = [
  {
    href: "/work",
    label: "Work",
    icon: "work",
    // Not /worktrees or /workflows: only Work and its own pages.
    here: (path) => path === "/work" || path.startsWith("/work/"),
  },
  {
    href: "/automations",
    label: "Automations",
    icon: "automation",
    here: (path) => path.startsWith("/automations"),
  },
  { href: "/usage", label: "Usage", icon: "usage", here: (path) => path === "/usage" },
  { href: "/settings", label: "Settings", icon: "settings", here: (path) => path === "/settings" },
];

const sessionsPage: Page = {
  href: "/",
  label: "Sessions",
  icon: "sessions",
  here: (path) => path === "/",
};

/** `aria-current` of a link to the page on screen. */
const currentIf = (here: boolean): "page" | undefined => (here ? "page" : undefined);

const LIST_TABS = "session-lists";

/** Sessions, then Archived with its count when there is one (workspace spec, section 5). */
const listTabs = (archived: number): Tab<SessionsTab>[] => [
  { id: "sessions", label: "Sessions" },
  archived > 0
    ? { id: "archived", label: "Archived", badge: String(archived) }
    : { id: "archived", label: "Archived" },
];

const emptyTabWords: Record<SessionsTab, string> = {
  sessions: "Every session is archived. The Archived tab lists them.",
  archived: "No archived session. A session that is over can be archived from its header.",
};

/** The sessions, or why there are none yet. */
function SessionsPanel() {
  const app = useContext(AppContext);
  const location = useLocation();
  const listed = createMemo(() => listedSessions(app.sessions(), sessionsTab()));
  return (
    <Switch>
      <Match when={app.sessions().length > 0}>
        <div class="flex border-b border-line">
          <PanelTabs
            label="Session lists"
            idBase={LIST_TABS}
            tabs={listTabs(countArchived(app.sessions()))}
            active={sessionsTab()}
            onSelect={chooseSessionsTab}
          />
        </div>
        <div
          role="tabpanel"
          id={tabPanelId(LIST_TABS, sessionsTab())}
          aria-labelledby={tabId(LIST_TABS, sessionsTab())}
        >
          <SessionSortControl value={sessionSort()} onChange={chooseSessionSort} />
          <Show
            when={listed().length > 0}
            fallback={<p class="p-3 text-sm text-muted">{emptyTabWords[sessionsTab()]}</p>}
          >
            <SessionList
              sessions={listed()}
              now={app.now()}
              openId={sessionIdFromPath(location.pathname)}
              sort={sessionSort()}
              loadPullRequests={(id) => app.work.sessionPullRequests(id)}
              onUnarchive={(id) => app.setArchived(id, false)}
            />
          </Show>
        </div>
      </Match>
      <Match when={app.sessionsError()}>
        {(message) => (
          <div role="alert" class="flex flex-col items-start gap-2 p-3 text-sm">
            <p>The server refused the session list: {message()}</p>
            <button type="button" class="btn" onClick={() => app.retry()}>
              Try again
            </button>
          </div>
        )}
      </Match>
      <Match when={!app.sessionsLoaded()}>
        <p class="p-3 text-sm text-muted">Loading sessions…</p>
      </Match>
      <Match when={true}>
        <div class="p-3 text-sm">
          <p class="font-medium">No sessions yet</p>
          <p class="mt-1 text-muted">
            Describe a task in the New session box and an agent will start on it.
          </p>
        </div>
      </Match>
    </Switch>
  );
}

const connectionWords = {
  open: "Connected",
  connecting: "Connecting…",
  reconnecting: "Reconnecting…",
};

/** What the app knows of itself, at the foot of the sidebar: the link, dry run, the plan, the build, the theme. */
function StatusFooter() {
  const app = useContext(AppContext);
  const theme = themeState();
  const window = createMemo(() => closestToFull(app.limits()));
  const health = () => {
    const state = app.health();
    return state.status === "ready" ? state.health : undefined;
  };
  return (
    <footer class="flex flex-col gap-0.5 border-t border-line px-3 py-1.5 text-xs text-muted">
      <div class="flex items-center gap-2">
        <span class="flex min-w-0 flex-1 items-center gap-1.5">
          <span
            aria-hidden="true"
            class={[
              "size-1.5 shrink-0 rounded-full bg-current",
              app.connection() === "open" ? "text-tone-success" : "text-tone-attention pulse",
            ]}
          />
          {connectionWords[app.connection()]}
        </span>
        <ThemeButton
          choice={theme.choice()}
          onChoose={(next) => theme.setChoice(next)}
          class="-mr-2"
        />
      </div>
      <Show when={health()?.dry_run}>
        <p>Dry run: agents are simulated</p>
      </Show>
      <div class="flex items-center justify-between gap-2">
        <Show when={window()} fallback={<span />}>
          {(limit) => (
            <a href="/usage" class="min-w-0 truncate hover:text-fg">
              {windowSummary(limit())}
            </a>
          )}
        </Show>
        <a href="/worktrees" class="shrink-0 hover:text-fg">
          Worktrees
        </a>
        <Show when={health()?.version}>
          {(version) => <span class="shrink-0 font-mono">v{version()}</span>}
        </Show>
      </div>
    </footer>
  );
}

const themeIcons: Record<string, IconName> = { system: "system", light: "sun", dark: "moon" };

/** Cycles System, Light, Dark: the same choice as Settings → Theme, one press away. */
function ThemeButton(props: {
  choice: "system" | "light" | "dark";
  onChoose: (next: "system" | "light" | "dark") => void;
  class?: string;
}) {
  const label = (choice: string) => themeChoices.find((one) => one.choice === choice)?.label;
  const next = () => nextThemeChoice(props.choice);
  return (
    <button
      type="button"
      class={["btn btn-ghost px-0", props.class]}
      aria-label={`Theme: ${label(props.choice)}. Switch to ${label(next())}`}
      title={`Theme: ${label(props.choice)}. Switch to ${label(next())}`}
      onClick={() => props.onChoose(next())}
    >
      <Icon name={themeIcons[props.choice] ?? "system"} />
    </button>
  );
}

/** A link of the app's own navigation, with its icon; only the icon while the sidebar is a rail. */
function PageLink(props: { page: Page; path: string; folded: boolean }) {
  return (
    <a
      href={props.page.href}
      class={[
        "flex min-h-11 items-center gap-2.5 rounded-md text-sm font-medium text-muted -outline-offset-2 hover:bg-sunken hover:text-fg aria-[current=page]:bg-sunken aria-[current=page]:text-fg",
        props.folded ? "justify-center" : "px-2",
      ]}
      aria-current={currentIf(props.page.here(props.path))}
      aria-label={props.folded ? props.page.label : undefined}
      title={props.folded ? props.page.label : undefined}
    >
      <Icon name={props.page.icon} />
      <Show when={!props.folded}>{props.page.label}</Show>
    </a>
  );
}

function FoldButton(props: { folded: boolean; controls: string; onToggle: () => void }) {
  const words = () =>
    `${titleWithKey(props.folded ? "Unfold the sidebar" : "Fold the sidebar", "fold-sidebar")}`;
  return (
    <button
      type="button"
      class="btn btn-ghost px-0"
      aria-controls={props.controls}
      aria-expanded={props.folded ? "false" : "true"}
      aria-label={words()}
      title={words()}
      onClick={() => props.onToggle()}
    >
      <Icon name="sidebar" />
    </button>
  );
}

/** The brand: the app's own icon and name, leading home; on the rail, centred like its icons. */
function Brand(props: { folded: boolean }) {
  return (
    <a
      href="/"
      class={[
        "flex min-h-11 min-w-11 items-center gap-2 text-base font-semibold",
        { "justify-center": props.folded },
      ]}
      aria-label={props.folded ? "Calin, home" : undefined}
    >
      <img src="/favicon.svg" alt="" class="size-5" />
      <Show when={!props.folded}>Calin</Show>
    </a>
  );
}

/**
 * The frame's left side. On a desk: brand, New session, the pages, what
 * needs the reader, the sessions and a status footer; resizable by its edge
 * and foldable to a rail of icons (button or Ctrl+B / Cmd+B), both kept in
 * this browser. On a phone it is the home screen's sessions list, and the
 * pages are in the bar at the bottom (`PhoneBar`).
 */
export function Sidebar() {
  const app = useContext(AppContext);
  const location = useLocation();
  const wide = createMediaQuery(WIDE_QUERY);
  const stored = loadSidebar();
  // A plain copy beside the signals: the key handler and the saves read it between updates.
  let current = {
    width: clampSidebarWidth(stored.width ?? SIDEBAR_DEFAULT),
    folded: stored.folded,
  };
  const [width, setWidth] = createSignal(current.width);
  const [folded, setFolded] = createSignal(current.folded);
  const asideId = createUniqueId();
  let aside: HTMLElement | undefined;

  function remember(next: { width?: number; folded?: boolean }, persist: boolean): void {
    current = { ...current, ...next };
    if (next.width !== undefined) setWidth(current.width);
    if (next.folded !== undefined) setFolded(current.folded);
    if (persist) saveSidebar(current);
  }
  const toggle = (): void => remember({ folded: !current.folded }, true);

  // The rail is a desk's: on a phone the sidebar is not there to fold.
  onSettled(() =>
    onCommand("fold-sidebar", () => {
      if (wide()) toggle();
    }),
  );

  const railed = (): boolean => wide() && folded();
  const needYou = () => summaryParts(app.sessions(), []).find((part) => part.key === "need");

  return (
    <>
      <aside
        id={asideId}
        ref={(element) => (aside = element)}
        aria-label="Sidebar"
        class={[
          "min-h-0 flex-col border-line lg:flex lg:flex-none lg:border-r lg:bg-surface",
          location.pathname === "/" ? "flex flex-1" : "hidden",
        ]}
        style={wide() && !folded() ? { width: `${width()}px` } : undefined}
      >
        <Show
          when={!railed()}
          fallback={
            <Rail
              asideId={asideId}
              path={location.pathname}
              needYou={needYou()}
              onUnfold={toggle}
            />
          }
        >
          <header class="flex min-h-11 items-center justify-between gap-2 border-b border-line px-3 lg:border-b-0">
            <Brand folded={false} />
            <Show when={wide()}>
              <FoldButton folded={false} controls={asideId} onToggle={toggle} />
            </Show>
          </header>
          <Show when={wide()}>
            <div class="flex flex-col gap-1 px-2 pb-2">
              <a href="/" class="btn btn-primary w-full gap-1.5">
                <Icon name="plus" />
                New session
              </a>
              {/* More of the app's pages; the sessions below stay the main navigation here. */}
              <div role="group" aria-label="Pages" class="mt-1 flex flex-col">
                <For each={pages}>
                  {(page) => <PageLink page={page} path={location.pathname} folded={false} />}
                </For>
              </div>
            </div>
          </Show>
          {/* An archived session needs nobody: it is over (workspace spec, section 5). */}
          <HomeSummary
            sessions={listedSessions(app.sessions(), "sessions")}
            limits={app.limits()}
            window={!wide()}
          />
          <nav
            aria-label="Sessions"
            class="min-h-0 flex-1 overflow-y-auto overscroll-contain lg:border-t lg:border-line"
          >
            <SessionsPanel />
          </nav>
          {/* Public mode, wide screens; on a phone it is in Settings, out of the header's way. */}
          <AccountControls class="hidden border-t border-line px-3 py-2 lg:flex" />
          <Show when={wide()}>
            <StatusFooter />
          </Show>
        </Show>
      </aside>
      <Show when={wide() && !folded()}>
        <ResizeEdge
          label="Resize the sidebar"
          side="right"
          width={width()}
          min={SIDEBAR_MIN}
          max={SIDEBAR_MAX}
          pane={() => aside}
          onResize={(next, persist) => remember({ width: clampSidebarWidth(next) }, persist)}
          onRelease={() => saveSidebar(current)}
        />
      </Show>
    </>
  );
}

/** The folded sidebar: icons only, each named for whoever hears it and on hover. */
function Rail(props: {
  asideId: string;
  path: string;
  needYou: { text: string; href?: string } | undefined;
  onUnfold: () => void;
}) {
  const app = useContext(AppContext);
  const theme = themeState();
  return (
    <div class="flex min-h-0 w-14 flex-1 flex-col items-center gap-1 py-1">
      <FoldButton folded={true} controls={props.asideId} onToggle={props.onUnfold} />
      <Brand folded={true} />
      <a href="/" class="btn btn-primary px-0" aria-label="New session" title="New session">
        <Icon name="plus" />
      </a>
      <div role="group" aria-label="Pages" class="flex w-full flex-col px-1.5">
        <For each={pages}>{(page) => <PageLink page={page} path={props.path} folded={true} />}</For>
      </div>
      <Show when={props.needYou}>
        {(part) => (
          <a
            href={part().href ?? "/"}
            class="flex min-h-11 items-center rounded-full px-1.5 text-xs font-semibold text-tone-attention"
            aria-label={part().text}
            title={part().text}
          >
            <span class="rounded-full bg-attention-soft px-1.5 py-0.5">
              {part().text.split(" ")[0]}
            </span>
          </a>
        )}
      </Show>
      <span class="flex-1" />
      <span
        role="img"
        aria-label={connectionWords[app.connection()]}
        title={connectionWords[app.connection()]}
        class={[
          "size-1.5 rounded-full bg-current",
          app.connection() === "open" ? "text-tone-success" : "text-tone-attention pulse",
        ]}
      />
      <ThemeButton choice={theme.choice()} onChoose={(next) => theme.setChoice(next)} />
    </div>
  );
}

/**
 * The phone's way between pages: a bar at the bottom of the home screen and
 * of every page but a session's (which needs its own bottom for the message
 * box), in reach of a thumb.
 */
export function PhoneBar(): JSX.Element {
  const location = useLocation();
  const wide = createMediaQuery(WIDE_QUERY);
  const shown = (): boolean => !wide() && sessionIdFromPath(location.pathname) === undefined;
  return (
    <Show when={shown()}>
      <nav aria-label="Pages" class="flex border-t border-line bg-surface">
        <For each={[sessionsPage, ...pages]}>
          {(page) => (
            <a
              href={page.href}
              class="flex min-h-11 flex-1 flex-col items-center justify-center gap-0.5 py-1 text-[0.6875rem] font-medium text-muted -outline-offset-2 aria-[current=page]:text-accent"
              aria-current={currentIf(page.here(location.pathname))}
            >
              <Icon name={page.icon} class="size-5" />
              {page.label}
            </a>
          )}
        </For>
      </nav>
    </Show>
  );
}
