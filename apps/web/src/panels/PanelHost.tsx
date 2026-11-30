import { useBeforeLeave } from "@solidjs/router";
import { createMemo, Errored, For, Loading, onSettled, Show, type Component } from "solid-js";
import { errorMessage } from "../lib/errors";
import type { SessionStore } from "../state/sessionStore";
import {
  sessionPath,
  sidePanels,
  type FileRequest,
  type FileTarget,
  type PanelId,
  type PanelLinks,
  type PanelProps,
  type SidePanel,
  type SidePanelId,
} from "./registry";

/** The panels opened so far, with `panel` added. Grows only: a panel joins when it is first shown. */
export function withShown(
  seen: ReadonlySet<SidePanelId> = new Set(),
  panel: SidePanelId | undefined,
): ReadonlySet<SidePanelId> {
  return panel === undefined || seen.has(panel) ? seen : new Set(seen).add(panel);
}

/**
 * What to ask before going to `to` while the panels hold `unsaved` work;
 * undefined lets it go. A link to another session or to the home page would
 * drop the panels and what they hold. Moving between this session's own
 * panels never does, and the browser's Back (a number) cannot be told apart
 * from that, so it is let through.
 */
export function leaveQuestion(
  unsaved: string | undefined,
  to: string | number,
  home: string,
): string | undefined {
  if (unsaved === undefined || typeof to !== "string") return undefined;
  const path = to.split(/[?#]/)[0];
  if (path === home || path.startsWith(`${home}/`)) return undefined;
  return `${unsaved} Leave this session and lose them?`;
}

/** Safari has no idle callback: a fixed delay after the session opens stands in. */
const WARM_WITHIN_MS = 2000;

const PanelLoading: Component<PanelProps> = () => <p class="p-3 text-sm text-muted">Loading…</p>;

function KeptPanel(props: {
  definition: SidePanel;
  store: SessionStore;
  active: boolean;
  links: PanelLinks;
  scope: string | undefined;
}) {
  // A definition is fixed for the life of its panel.
  const Fallback = props.definition.fallback ?? PanelLoading;
  return (
    // Hidden, not unmounted: an editor keeps its unsaved text and a terminal its shell.
    <div hidden={!props.active} class="flex min-h-0 min-w-0 flex-1 flex-col">
      {/* The page's outline: the session is the h1, each panel an h2 under it. */}
      <h2 class="sr-only">{props.definition.label}</h2>
      {/* One boundary per panel: its code is fetched when it is first shown, and a failed
          fetch (a deploy in between, a dropped connection) takes down that panel only. */}
      <Errored
        fallback={(error) => (
          <div role="alert" class="flex flex-1 flex-col items-center justify-center gap-3 p-6">
            <p class="text-sm">This panel could not be loaded: {errorMessage(error())}</p>
            <button type="button" class="btn" onClick={() => location.reload()}>
              Reload
            </button>
          </div>
        )}
      >
        <Loading
          fallback={
            <Fallback
              store={props.store}
              active={props.active}
              links={props.links}
              scope={props.scope}
            />
          }
        >
          <props.definition.component
            store={props.store}
            active={props.active}
            links={props.links}
            scope={props.scope}
          />
        </Loading>
      </Errored>
    </div>
  );
}

/**
 * The side panels of one session. A panel is mounted the first time it is
 * shown and then kept, hidden while another one shows, until the session
 * screen itself goes away; a panel that was never opened is never loaded.
 *
 * The host is created once per session screen and renders into one element,
 * handed to `ref`. The layout on screen adopts that element through
 * `PanelOutlet`, so switching between the phone and the wide layout moves the
 * live panels instead of mounting them again.
 */
export function PanelHost(props: {
  store: SessionStore;
  /** The panel on screen; none while the transcript has the screen or the side pane is collapsed. */
  panel: SidePanelId | undefined;
  /** The session repo id the panels are scoped to (see `PanelProps.scope`). */
  scope?: string;
  /** The last file asked for, by a panel or by the transcript; see `PanelLinks.fileRequest`. */
  fileRequest: FileRequest | undefined;
  /** A panel asks for a file: the screen records the request and shows the Files panel. */
  onOpenFile: (target: FileTarget) => void;
  onDraftMessage: (text: string) => void;
  onOpenPanel: (panel: PanelId) => void;
  onShowAgent: (agentId: string) => void;
  onShowItem: (itemId: string) => void;
  /** What unsaved work the panels hold, for whoever must not lose it too (the sign-in screen). */
  onUnsavedWork?: (description: string | undefined) => void;
  ref: (element: HTMLDivElement) => void;
}) {
  const opened = createMemo<ReadonlySet<SidePanelId>>((previous) =>
    withShown(previous, props.panel),
  );

  let unsaved: string | undefined;
  const links: PanelLinks = {
    openFile: (target) => props.onOpenFile(target),
    fileRequest: () => props.fileRequest,
    setUnsavedWork(description) {
      unsaved = description;
      props.onUnsavedWork?.(description);
    },
    draftMessage: (text) => props.onDraftMessage(text),
    openPanel: (panel) => props.onOpenPanel(panel),
    showAgent: (agentId) => props.onShowAgent(agentId),
    showItem: (itemId) => props.onShowItem(itemId),
  };

  // Warm what a panel needs once the session is on screen and the page has nothing better to do.
  onSettled(() => {
    const warm = (): void => {
      for (const panel of sidePanels) panel.warm?.();
    };
    if (typeof requestIdleCallback === "function") {
      const handle = requestIdleCallback(warm, { timeout: WARM_WITHIN_MS });
      return () => cancelIdleCallback(handle);
    }
    const timer = setTimeout(warm, WARM_WITHIN_MS);
    return () => clearTimeout(timer);
  });

  const home = sessionPath(props.store.id);
  useBeforeLeave((leave) => {
    if (leave.defaultPrevented) return;
    const question = leaveQuestion(unsaved, leave.to, home);
    if (question !== undefined && !window.confirm(question)) leave.preventDefault();
  });

  return (
    <div ref={props.ref} class="flex min-h-0 min-w-0 flex-1 flex-col">
      <For each={sidePanels}>
        {(definition) => (
          <Show when={opened().has(definition.id)}>
            <KeptPanel
              definition={definition}
              store={props.store}
              active={props.panel === definition.id}
              links={links}
              scope={props.scope}
            />
          </Show>
        )}
      </For>
    </div>
  );
}

/** Where the kept panels show: whichever layout is on screen adopts their element. */
export function PanelOutlet(props: { panels: HTMLElement | undefined }) {
  return (
    <div
      class="flex min-h-0 min-w-0 flex-1 flex-col"
      ref={(slot) => {
        const panels = props.panels;
        if (panels) slot.append(panels);
      }}
    />
  );
}
