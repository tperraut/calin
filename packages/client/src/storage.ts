// Storage can be missing, full or forbidden (private windows, blocked site
// data). Every access is guarded: the app works the same, it just forgets.

/** The JSON stored under `key`, or undefined when there is none or it cannot be read. */
export function readStored(key: string): unknown {
  try {
    const raw = localStorage.getItem(key);
    return raw === null ? undefined : JSON.parse(raw);
  } catch {
    return undefined;
  }
}

/** Stores `value` as JSON under `key`; a refusal is ignored. */
export function writeStored(key: string, value: unknown): void {
  try {
    localStorage.setItem(key, JSON.stringify(value));
  } catch {
    // Nothing to do: the next visit starts from the defaults.
  }
}

const BROWSER_KEY = "calin.browserKey.v1";

/**
 * The half of this browser's pairing secret the page keeps (GitHub work spec, section 7). Kept
 * per origin, port included, which a cookie is not; lost with the site's data, after which the
 * browser pairs again with a code.
 */
export function loadBrowserKey(): string | undefined {
  const key = readStored(BROWSER_KEY);
  return typeof key === "string" ? key : undefined;
}

export function saveBrowserKey(key: string): void {
  writeStored(BROWSER_KEY, key);
}

/** After this browser was unpaired: the key opens nothing any more. */
export function forgetBrowserKey(): void {
  try {
    localStorage.removeItem(BROWSER_KEY);
  } catch {
    // Nothing to do: a key the server forgot is refused anyway.
  }
}
