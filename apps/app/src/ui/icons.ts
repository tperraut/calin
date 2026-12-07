// Every icon of the app, by what it means, mapped to one Material Symbols (outlined, weight 400)
// name. Each is bundled as one SVG path: ~0.2-1.7 kB per icon instead of the 4 MB icon font.
// A screen names the meaning (`pin`), never the Material name, so one change here moves every
// place that shows it.
import accountTree from "@material-symbols/svg-400/outlined/account_tree.svg?raw";
import add from "@material-symbols/svg-400/outlined/add.svg?raw";
import archive from "@material-symbols/svg-400/outlined/archive.svg?raw";
import arrowBack from "@material-symbols/svg-400/outlined/arrow_back.svg?raw";
import arrowDropDown from "@material-symbols/svg-400/outlined/arrow_drop_down.svg?raw";
import arrowRight from "@material-symbols/svg-400/outlined/arrow_right.svg?raw";
import arrowOutward from "@material-symbols/svg-400/outlined/arrow_outward.svg?raw";
import arrowUpward from "@material-symbols/svg-400/outlined/arrow_upward.svg?raw";
import editSquare from "@material-symbols/svg-400/outlined/edit_square.svg?raw";
import attachFile from "@material-symbols/svg-400/outlined/attach_file.svg?raw";
import book2 from "@material-symbols/svg-400/outlined/book_2.svg?raw";
import cancel from "@material-symbols/svg-400/outlined/cancel.svg?raw";
import check from "@material-symbols/svg-400/outlined/check.svg?raw";
import checkCircle from "@material-symbols/svg-400/outlined/check_circle.svg?raw";
import close from "@material-symbols/svg-400/outlined/close.svg?raw";
import code from "@material-symbols/svg-400/outlined/code.svg?raw";
import contentCopy from "@material-symbols/svg-400/outlined/content_copy.svg?raw";
import deleteIcon from "@material-symbols/svg-400/outlined/delete.svg?raw";
import difference from "@material-symbols/svg-400/outlined/difference.svg?raw";
import draft from "@material-symbols/svg-400/outlined/draft.svg?raw";
import fitScreen from "@material-symbols/svg-400/outlined/fit_screen.svg?raw";
import help from "@material-symbols/svg-400/outlined/help.svg?raw";
import inbox from "@material-symbols/svg-400/outlined/inbox.svg?raw";
import keep from "@material-symbols/svg-400/outlined/keep.svg?raw";
import leftPanelClose from "@material-symbols/svg-400/outlined/left_panel_close.svg?raw";
import linkOff from "@material-symbols/svg-400/outlined/link_off.svg?raw";
import lock from "@material-symbols/svg-400/outlined/lock.svg?raw";
import monitorHeart from "@material-symbols/svg-400/outlined/monitor_heart.svg?raw";
import openInNew from "@material-symbols/svg-400/outlined/open_in_new.svg?raw";
import playCircle from "@material-symbols/svg-400/outlined/play_circle.svg?raw";
import pullRequest from "@material-symbols/svg-400/outlined/pull_request.svg?raw";
import remove from "@material-symbols/svg-400/outlined/remove.svg?raw";
import rightPanelClose from "@material-symbols/svg-400/outlined/right_panel_close.svg?raw";
import schedule from "@material-symbols/svg-400/outlined/schedule.svg?raw";
import search from "@material-symbols/svg-400/outlined/search.svg?raw";
import stop from "@material-symbols/svg-400/outlined/stop.svg?raw";
import stopCircle from "@material-symbols/svg-400/outlined/stop_circle.svg?raw";
import terminal from "@material-symbols/svg-400/outlined/terminal.svg?raw";
import tune from "@material-symbols/svg-400/outlined/tune.svg?raw";
import unarchive from "@material-symbols/svg-400/outlined/unarchive.svg?raw";
import upload from "@material-symbols/svg-400/outlined/upload.svg?raw";
import verifiedUser from "@material-symbols/svg-400/outlined/verified_user.svg?raw";
import visibility from "@material-symbols/svg-400/outlined/visibility.svg?raw";

/** The viewBox every Material Symbols SVG is drawn in. */
export const MATERIAL_VIEWBOX = "0 -960 960 960";

/** The drawing of an SVG file: its paths' data, one after the other. */
export function pathOf(svg: string): string {
  return [...svg.matchAll(/\sd="([^"]+)"/g)].map((match) => match[1]).join(" ");
}

/**
 * Meaning → [Material Symbols name, its SVG]. The name is kept for the record and the tests;
 * docs/guide.md lists the same table.
 */
const MATERIAL = {
  // The six states of a task (README "Colours")
  question: ["help", help],
  permission: ["lock", lock],
  error: ["cancel", cancel],
  review: ["visibility", visibility],
  working: ["play_circle", playCircle],
  done: ["check_circle", checkCircle],

  // Top bar, bottom bar and status bar
  newTask: ["edit_square", editSquare],
  search: ["search", search],
  inbox: ["inbox", inbox],
  github: ["pull_request", pullRequest],
  settings: ["tune", tune],
  leftPanel: ["left_panel_close", leftPanelClose],
  rightPanel: ["right_panel_close", rightPanelClose],
  scheduled: ["schedule", schedule],
  doctor: ["monitor_heart", monitorHeart],
  back: ["arrow_back", arrowBack],

  // Task rows and sections
  repo: ["book_2", book2],
  pullRequest: ["pull_request", pullRequest],
  pin: ["keep", keep],
  archive: ["archive", archive],
  unarchive: ["unarchive", unarchive],
  delete: ["delete", deleteIcon],
  revoke: ["link_off", linkOff],
  folded: ["arrow_right", arrowRight],
  unfolded: ["arrow_drop_down", arrowDropDown],
  openExternal: ["open_in_new", openInNew],
  goToAgent: ["arrow_outward", arrowOutward],

  // Task tools
  flow: ["account_tree", accountTree],
  changes: ["difference", difference],
  ship: ["upload", upload],
  terminal: ["terminal", terminal],
  editor: ["code", code],
  artifacts: ["draft", draft],
  stopTask: ["stop_circle", stopCircle],

  // Composer and graph
  attach: ["attach_file", attachFile],
  send: ["arrow_upward", arrowUpward],
  interrupt: ["stop", stop],
  permissions: ["verified_user", verifiedUser],
  zoomIn: ["add", add],
  zoomOut: ["remove", remove],
  fit: ["fit_screen", fitScreen],
  copy: ["content_copy", contentCopy],
  copied: ["check", check],
  close: ["close", close],
} as const satisfies Record<string, readonly [string, string]>;

export type MaterialIconName = keyof typeof MATERIAL;

/** Zed and VS Code keep their own marks, from their brand assets (as drawn in the prototype). */
const BRANDS = {
  zed: {
    label: "Zed",
    fill: "var(--c-text)",
    d: "M2.25 1.5a.75.75 0 0 0-.75.75v16.5H0V2.25A2.25 2.25 0 0 1 2.25 0h20.095c1.002 0 1.504 1.212.795 1.92L10.764 14.298h3.486V12.75h1.5v1.922a1.125 1.125 0 0 1-1.125 1.125H9.264l-2.578 2.578h11.689V9h1.5v9.375a1.5 1.5 0 0 1-1.5 1.5H5.185L2.562 22.5H21.75a.75.75 0 0 0 .75-.75V5.25H24v16.5A2.25 2.25 0 0 1 21.75 24H1.655C.653 24 .151 22.788.86 22.08L13.19 9.75H9.75v1.5h-1.5V9.375A1.125 1.125 0 0 1 9.375 8.25h5.314l2.625-2.625H5.625V15h-1.5V5.625a1.5 1.5 0 0 1 1.5-1.5h13.19L21.438 1.5z",
  },
  vscode: {
    label: "VS Code",
    fill: "#23a9f2",
    d: "M23.15 2.587L18.21.21a1.494 1.494 0 0 0-1.705.29l-9.46 8.63-4.12-3.128a.999.999 0 0 0-1.276.057L.327 7.261A1 1 0 0 0 .326 8.74L3.899 12 .326 15.26a1 1 0 0 0 .001 1.479L1.65 17.94a.999.999 0 0 0 1.276.057l4.12-3.128 9.46 8.63a1.492 1.492 0 0 0 1.704.29l4.942-2.377A1.5 1.5 0 0 0 24 20.06V3.939a1.5 1.5 0 0 0-.85-1.352zm-5.146 14.861L10.826 12l7.178-5.448v10.896z",
  },
} as const;

export type BrandIconName = keyof typeof BRANDS;
export type IconName = MaterialIconName | BrandIconName;

/** What `Icon` draws: the viewBox, the path and, for a brand mark, its own colour. */
export type IconDrawing = { viewBox: string; d: string; fill?: string };

const drawings = new Map<IconName, IconDrawing>();
for (const [name, [, svg]] of Object.entries(MATERIAL)) {
  drawings.set(name as MaterialIconName, { viewBox: MATERIAL_VIEWBOX, d: pathOf(svg) });
}
for (const [name, brand] of Object.entries(BRANDS)) {
  drawings.set(name as BrandIconName, { viewBox: "0 0 24 24", d: brand.d, fill: brand.fill });
}

export function iconDrawing(name: IconName): IconDrawing {
  // Every name of the type is in the map: it is filled from the same two tables.
  return drawings.get(name) as IconDrawing;
}

/** The Material Symbols name behind each meaning, for the guide and the tests. */
export const materialNames: Readonly<Record<MaterialIconName, string>> = Object.fromEntries(
  Object.entries(MATERIAL).map(([meaning, [material]]) => [meaning, material]),
) as Record<MaterialIconName, string>;

export const iconNames = [...drawings.keys()];
