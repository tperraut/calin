import { lazy, type Accessor, type Component } from "solid-js";
import type { SessionStore } from "../state/sessionStore";
import { loadTerminalModule } from "./terminal/load";
import { TerminalLoading } from "./terminal/Starting";

/** A file of one of the session's repos; `path` is relative to the repo root. */
export type FileTarget = { sessionRepoId: string; path: string };

/** `seq` tells apart two requests for the same file. */
export type FileRequest = { target: FileTarget; seq: number };

/** What one panel can ask of the others. */
export type PanelLinks = {
  /** Shows the Files panel with `target` open. */
  openFile(target: FileTarget): void;
  /** The last file asked for. It outlives the request, so a Files panel that mounts later still sees it. */
  fileRequest: Accessor<FileRequest | undefined>;
  /**
   * Says what would be lost by leaving the session now, or `undefined` once
   * nothing would: the session screen asks before it navigates away.
   */
  setUnsavedWork(description: string | undefined): void;
  /** Puts `text` in the message box and moves the focus there. Nothing is sent. */
  draftMessage(text: string): void;
  /** Shows another panel of this session. */
  openPanel(panel: PanelId): void;
  /** Shows the transcript with only the rows of one of this session's agents. */
  showAgent(agentId: string): void;
  /** Shows the transcript scrolled to one item (a tool call, a message of the agent). */
  showItem(itemId: string): void;
};

/**
 * What every workspace panel receives. The store is the session's live state:
 * `store.repos()` is its repo set (primary first), `store.view().changedFiles`
 * the files touched so far, and `store.view().changesRevision` goes up with
 * every file change, so a panel refetches when it moves.
 *
 * A panel is mounted the first time it is shown and stays mounted, hidden,
 * while another one shows: `active` says which of the two it is in.
 */
export type PanelProps = {
  store: SessionStore;
  active: boolean;
  links: PanelLinks;
  /**
   * The session repo id the reader scoped the session to from its repo strip;
   * absent for every repo. Changes, Files and Terminal show that repo only.
   */
  scope?: string;
};

export type SidePanelId = "changes" | "files" | "terminal" | "graph";

/** The transcript is the session itself; the others are the panels beside it. */
export type PanelId = "transcript" | SidePanelId;

export type SidePanel = {
  /** Also the last segment of the panel's address: `/s/:id/<id>`. */
  id: SidePanelId;
  label: string;
  component: Component<PanelProps>;
  /** Shown while the panel's code loads; a plain "Loading…" when absent. */
  fallback?: Component<PanelProps>;
  /** Fetches what the panel needs ahead of its first showing, when the page is idle. */
  warm?: () => void;
};

/**
 * The panels beside the transcript, in tab order. To add one: write its
 * component as the default export of a module in this folder, add its id to
 * `SidePanelId` and an entry here. Each is its own chunk, fetched the first
 * time it is shown, or earlier when it has `warm` and the page is idle; from then
 * on `PanelHost` keeps it alive for as long as the session is open.
 */
const terminalPanel = lazy(() => import("./TerminalPanel"));

export const sidePanels: readonly SidePanel[] = [
  { id: "changes", label: "Changes", component: lazy(() => import("./ChangesPanel")) },
  { id: "files", label: "Files", component: lazy(() => import("./FilesPanel")) },
  {
    id: "terminal",
    label: "Terminal",
    component: terminalPanel,
    fallback: TerminalLoading,
    // xterm.js is the largest chunk: fetched and parsed on the click, it came before the socket.
    warm: () => void Promise.all([terminalPanel.preload(), loadTerminalModule()]).catch(() => {}),
  },
  { id: "graph", label: "Graph", component: lazy(() => import("./GraphPanel")) },
];

export const sidePanelIds: readonly string[] = sidePanels.map((panel) => panel.id);

/** The panel an address segment names; the transcript when there is none. */
export function panelFromSegment(segment: string | undefined): PanelId {
  return sidePanels.find((panel) => panel.id === segment)?.id ?? "transcript";
}

/** The session an address is in, if it is in one. */
export function sessionIdFromPath(pathname: string): string | undefined {
  const match = /^\/s\/([^/]+)/.exec(pathname);
  if (!match) return undefined;
  try {
    return decodeURIComponent(match[1]);
  } catch {
    return undefined;
  }
}

/**
 * Address of a session, on the given panel, scoped to the repo named `repo`
 * when there is one (`?repo=`, a query like the usage page's `?days=`).
 */
export function sessionPath(id: string, panel: PanelId = "transcript", repo?: string): string {
  const base = `/s/${encodeURIComponent(id)}`;
  const path = panel === "transcript" ? base : `${base}/${panel}`;
  return repo === undefined ? path : `${path}?repo=${encodeURIComponent(repo)}`;
}
