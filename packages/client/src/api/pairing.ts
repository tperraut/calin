import type { Api } from "./http";

/**
 * Local mode: the first browser to open Calin pairs, and only a paired browser confirms an
 * action (GitHub work spec, section 7). Others pair with a code, in Settings.
 */
export async function pairIfFirst(api: Pick<Api, "getBrowser" | "pairBrowser">): Promise<boolean> {
  try {
    const browser = await api.getBrowser();
    if (!browser.first) return false;
    await api.pairBrowser();
    return true;
  } catch {
    // Settings says whether this browser is paired, and pairs it with a code.
    return false;
  }
}
