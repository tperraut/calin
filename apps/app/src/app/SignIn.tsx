// Public mode: what stands in for the app while nobody is signed in, and the way out once signed
// in. Neither has a design in docs/design/redesign; both stay as plain as the base components.
import { createSignal, Show, useContext } from "solid-js";
import { Button } from "../ui/Button";
import type { Auth } from "./auth";
import { AppDataContext } from "./data";
import { messageOf } from "./errors";

/** The whole window, in place of the layout. */
export function SignInScreen(props: { auth: Auth; ended: boolean }) {
  return (
    <main class="flex h-dvh flex-col items-center justify-center gap-4 bg-window p-6 text-center text-text">
      {/* The app's own icon, served from its origin: the one picture of the brand there is. */}
      <img src="/favicon.svg" alt="" width="48" height="48" />
      <h1 class="m-0 text-title">Calin</h1>
      <p class="m-0 max-w-sm text-muted">
        {props.ended
          ? "Your session ended. Sign in again."
          : "Sign in to reach the agents on this server."}
      </p>
      <Button variant="primary" onClick={() => props.auth.signIn()}>
        Sign in
      </Button>
    </main>
  );
}

/** Who is signed in, and Sign out. Nothing in local mode. */
export function Account() {
  const { auth } = useContext(AppDataContext);
  const [busy, setBusy] = createSignal(false);
  const [failure, setFailure] = createSignal<string | undefined>();
  const identity = () => {
    const state = auth.state();
    return state.status === "signed_in" ? state.identity : undefined;
  };
  const signOut = async () => {
    setBusy(true);
    setFailure(undefined);
    try {
      await auth.signOut();
    } catch (error) {
      setFailure(messageOf(error));
      setBusy(false);
    }
  };
  return (
    <Show when={identity() !== undefined}>
      <section aria-label="Account" class="mx-3 my-2 flex flex-col gap-2 desk:mx-2 desk:my-1">
        <div class="flex min-w-0 items-center justify-between gap-2">
          <p class="m-0 min-w-0 truncate text-muted" title={identity()}>
            Signed in as <span class="text-text">{identity() || "an unnamed identity"}</span>
          </p>
          <Button size="small" disabled={busy()} onClick={() => void signOut()}>
            {busy() ? "Signing out…" : "Sign out"}
          </Button>
        </div>
        <Show when={failure()}>
          {(why) => (
            <p role="alert" class="m-0 text-small text-error">
              Could not sign out: {why()}
            </p>
          )}
        </Show>
      </section>
    </Show>
  );
}
