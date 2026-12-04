import { AUTH_LOGIN_PATH } from "./api/http";

/**
 * Where the Sign in button sends the browser. `next` is the in-app location
 * (path and query) the server returns to afterwards; anything that could read
 * as another origin (`//host`, `/\host`) becomes `/` (remote-access spec, section 2).
 */
export function signInUrl(location: Pick<Location, "pathname" | "search">): string {
  const path = location.pathname;
  const safe = path.startsWith("/") && !path.startsWith("//") && !path.startsWith("/\\");
  const next = safe ? path + location.search : "/";
  return `${AUTH_LOGIN_PATH}?next=${encodeURIComponent(next)}`;
}
