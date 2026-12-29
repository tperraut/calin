// The devices that may use this Calin, as Settings, This browser lists them (GitHub work spec,
// section 7.2): the paired browsers in local mode; the signed-in browsers and the device tokens
// in public mode (remote-access spec, sections 3 and 4). Ids only: never a key, token or hash.
import type { AuthSessionInfo } from "@calin/client/gen/AuthSessionInfo";
import type { DeviceTokenInfo } from "@calin/client/gen/DeviceTokenInfo";
import type { PairedBrowserInfo } from "@calin/client/gen/PairedBrowserInfo";

export type DeviceKind = "paired" | "session" | "token";

/** One row of the list, whatever kind of device it is. */
export type Device = {
  kind: DeviceKind;
  /** What the server's revoke route takes. */
  id: string;
  /** "Firefox on Linux", or the token's name. */
  label: string;
  /** The raw user agent, for the tooltip of the label. */
  title?: string;
  /** What kind of device it is, as a few words: "Paired with a code". */
  kindLabel: string;
  /** The browser showing this page. */
  current: boolean;
  /** "Paired", "Signed in", "Created": what `since` is. */
  sinceLabel: string;
  /** Unix milliseconds. */
  since: number;
  /** Unix milliseconds; null when never seen or used. */
  lastSeen: number | null;
  /** Why it cannot be revoked, when it cannot. */
  kept?: string;
};

/** The limit the server holds a token's name to (`validDeviceName` in server/internal/auth/store.go). */
export const TOKEN_NAME_MAX = 80;

/** Why a device token name cannot be sent, or undefined when it can. */
export function tokenNameProblem(name: string): string | undefined {
  // Characters, not UTF-16 units: an emoji counts once.
  const length = Array.from(name.trim()).length;
  if (length === 0) return "Give the token a name.";
  if (length > TOKEN_NAME_MAX) return `Keep the name to ${TOKEN_NAME_MAX} characters.`;
  return undefined;
}

const RAW_UA_MAX = 60;

// Order matters: Edge and Opera also say Chrome, Chrome also says Safari.
const BROWSERS: ReadonlyArray<readonly [RegExp, string]> = [
  [/\bEdg(?:e|A|iOS)?\//, "Edge"],
  [/\b(?:OPR|Opera)\//, "Opera"],
  [/\bSamsungBrowser\//, "Samsung Internet"],
  [/\b(?:Firefox|FxiOS)\//, "Firefox"],
  [/\b(?:HeadlessChrome|Chrome|CriOS|Chromium)\//, "Chrome"],
  [/\bVersion\/[\d.]+.*\bSafari\//, "Safari"],
];

const SYSTEMS: ReadonlyArray<readonly [RegExp, string]> = [
  [/\biPad\b/, "iPadOS"],
  [/\b(?:iPhone|iPod)\b/, "iOS"],
  [/\bAndroid\b/, "Android"],
  [/\bCrOS\b/, "ChromeOS"],
  [/\bWindows\b/, "Windows"],
  [/\bMac OS X\b|\bMacintosh\b/, "macOS"],
  [/\bLinux\b/, "Linux"],
];

const firstMatch = (ua: string, table: ReadonlyArray<readonly [RegExp, string]>) =>
  table.find(([pattern]) => pattern.test(ua))?.[1];

/** "Firefox on Linux", "Safari on iOS"; the raw text, cut short, for a browser it does not know. */
export function describeUserAgent(ua: string | null): string {
  const raw = (ua ?? "").trim();
  if (raw === "") return "Unknown browser";
  const browser = firstMatch(raw, BROWSERS);
  const system = firstMatch(raw, SYSTEMS);
  if (browser !== undefined && system !== undefined) return `${browser} on ${system}`;
  if (browser !== undefined) return browser;
  return raw.length > RAW_UA_MAX ? `${raw.slice(0, RAW_UA_MAX - 1)}…` : raw;
}

const PAIRED_KIND = {
  first: "First browser, no code",
  code: "Paired with a code",
} as const;

/** The paired browsers (local mode); the only one left is kept, as the server keeps it. */
export function pairedDevices(browsers: readonly PairedBrowserInfo[]): Device[] {
  return browsers.map((browser) => ({
    kind: "paired",
    id: browser.id,
    label: describeUserAgent(browser.user_agent),
    title: browser.user_agent ?? undefined,
    kindLabel: browser.paired_with === null ? "Paired browser" : PAIRED_KIND[browser.paired_with],
    current: browser.current,
    sinceLabel: "Paired",
    since: browser.paired_at,
    lastSeen: browser.last_seen_at,
    kept:
      browsers.length === 1
        ? "The only paired browser stays: pair another one before you revoke it"
        : undefined,
  }));
}

/** The signed-in browsers, then the device tokens (public mode). */
export function accountDevices(
  sessions: readonly AuthSessionInfo[],
  tokens: readonly DeviceTokenInfo[],
): Device[] {
  return [
    ...sessions.map((session): Device => ({
      kind: "session",
      id: session.id,
      label: describeUserAgent(session.user_agent),
      title: session.user_agent ?? undefined,
      kindLabel: "Signed-in browser",
      current: session.current,
      sinceLabel: "Signed in",
      since: session.created_at,
      lastSeen: session.last_used_at,
    })),
    ...tokens.map((token): Device => ({
      kind: "token",
      id: token.id,
      label: token.name,
      kindLabel: "Device token",
      current: false,
      sinceLabel: "Created",
      since: token.created_at,
      lastSeen: token.last_used_at,
    })),
  ];
}

/** What the revoke button says in its tooltip, and what its dialog asks and tells. */
export type Revocation = { action: string; title: string; confirm: string; text: string };

export function revocationOf(device: Device): Revocation {
  if (device.kind === "paired" && device.current) {
    return {
      action: "Revoke this browser",
      title: "Revoke this browser?",
      confirm: "Revoke this browser",
      text:
        "This browser stops being paired at once. It still reads Calin, but cannot start tasks, " +
        "answer agents, change settings or confirm actions until it pairs again, with a code " +
        "from another paired browser.",
    };
  }
  if (device.kind === "paired") {
    return {
      action: `Revoke ${device.label}`,
      title: `Revoke “${device.label}”?`,
      confirm: "Revoke the browser",
      text:
        "It stops being paired at once: it cannot start tasks, answer agents, change settings " +
        "or confirm actions any more, its open pages stop getting live updates, and a pairing " +
        "code it made stops working. To use it again, pair it with a new code.",
    };
  }
  if (device.kind === "session" && device.current) {
    return {
      action: "Sign out this browser",
      title: "Sign out this browser?",
      confirm: "Sign out",
      text: "This browser signs out now. Sign in again to use Calin here.",
    };
  }
  if (device.kind === "session") {
    return {
      action: `Sign out ${device.label}`,
      title: `Sign out “${device.label}”?`,
      confirm: "Sign out the browser",
      text: "That browser is signed out at once, its open pages included. It can sign in again.",
    };
  }
  return {
    action: `Revoke the token ${device.label}`,
    title: `Revoke the token “${device.label}”?`,
    confirm: "Revoke the token",
    text: "Anything still using this token loses access at once. It cannot be brought back.",
  };
}
