import { API_BASE } from "./http";
import { loadBrowserKey } from "../lib/prefs";

/** The address of a socket at `path` under the API, on the page's host: `wss:` when the page is `https:`. */
export function socketUrl(location: Pick<Location, "protocol" | "host">, path: string): string {
  const scheme = location.protocol === "https:" ? "wss:" : "ws:";
  return `${scheme}//${location.host}${API_BASE}${path}`;
}

/** The subprotocol the server answers on both sockets (`calin_proto::SOCKET_PROTOCOL`). */
const SOCKET_PROTOCOL = "calin";
/** Before the key in the subprotocol that carries it (`calin_proto::SOCKET_KEY_PREFIX`). */
const SOCKET_KEY_PREFIX = "calin-browser-key.";

/**
 * What a socket offers as subprotocols: this browser's pairing key, since a handshake takes no
 * header of the page's own (GitHub work spec, 7.1). None before pairing, or with sign-in.
 */
export function socketProtocols(key: string | undefined = loadBrowserKey()): string[] {
  return key === undefined ? [] : [SOCKET_PROTOCOL, SOCKET_KEY_PREFIX + key];
}

/** A JSON text frame with a string `op`, or undefined for anything else. */
export function parseOpFrame<T extends { op: string }>(data: string): T | undefined {
  let value: unknown;
  try {
    value = JSON.parse(data);
  } catch {
    return undefined;
  }
  if (typeof value !== "object" || value === null || !("op" in value)) return undefined;
  if (typeof value.op !== "string") return undefined;
  // Shapes beyond `op` are the contract's business; unknown ops are dropped by the caller.
  return value as T;
}
