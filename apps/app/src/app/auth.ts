// Who this browser is to the server: local mode, signed in, or signed out (public mode).
// Remote-access spec, sections 2 and 3: the app never redirects by itself, so a sign-in that
// keeps failing cannot loop; the user clicks Sign in.
import { HttpError, type Api } from "@calin/client/api/http";
import { signInUrl } from "@calin/client/signIn";
import { createSignal, type Accessor } from "solid-js";

export type AuthState =
  | { status: "checking" }
  /** `GET /me` failed for another reason than a 401: the app shows its own failures. */
  | { status: "unknown" }
  | { status: "local" }
  | { status: "signed_in"; identity: string }
  /** `ended`: this browser was signed in, and the server stopped accepting it. */
  | { status: "signed_out"; ended: boolean };

export type Auth = {
  state: Accessor<AuthState>;
  /** Asks the server who this is and listens for any 401; the returned function stops. */
  start(): () => void;
  /** Leaves for the provider, to come back to this very address. */
  signIn(): void;
  signOut(): Promise<void>;
};

export function createAuth(
  api: Pick<Api, "me" | "logout" | "onUnauthorized">,
  leave: (url: string) => void = (url) => window.location.assign(url),
): Auth {
  const [state, setState] = createSignal<AuthState>({ status: "checking" });
  const signedOut = () =>
    setState((now) =>
      now.status === "signed_out"
        ? now
        : { status: "signed_out", ended: now.status === "signed_in" },
    );
  return {
    state,
    start() {
      const stop = api.onUnauthorized(signedOut);
      api.me().then(
        (me) => {
          if (state().status === "signed_out") return;
          setState(
            me.mode === "local"
              ? { status: "local" }
              : { status: "signed_in", identity: me.identity ?? "" },
          );
        },
        (error: unknown) => {
          // A 401 reached `onUnauthorized` already.
          if (!(error instanceof HttpError && error.status === 401))
            setState({ status: "unknown" });
        },
      );
      return stop;
    },
    signIn() {
      leave(signInUrl(window.location));
    },
    async signOut() {
      await api.logout();
      setState({ status: "signed_out", ended: false });
    },
  };
}
