// Private network mode: what stands in for the app in a browser that reached Calin through a
// trusted private origin and is not paired (private network spec, sections 4 and 8). The server
// answers it nothing but pairing, so the app shows nothing else, as the sign-in screen does in
// public mode.
import { useNavigate } from "@solidjs/router";
import { useContext } from "solid-js";
import { href } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { codeFromFragment } from "./model";
import { PairThisBrowser } from "./PairThisBrowser";

/** The whole window, in place of the layout. */
export function PairScreen() {
  const { auth } = useContext(AppDataContext);
  const navigate = useNavigate();
  // A pairing link lands here too: its code leaves the address at once, as on `/pair`.
  const code = codeFromFragment(window.location.hash);
  if (window.location.hash !== "") {
    window.history.replaceState(null, "", `${window.location.pathname}${window.location.search}`);
  }
  const paired = () => {
    if (window.location.pathname === href({ view: "pair" })) {
      navigate(href({ view: "inbox" }), { replace: true });
    }
    auth.paired();
  };
  return (
    <main class="flex min-h-dvh flex-col items-center justify-center gap-4 bg-window p-4 text-text">
      {/* The app's own icon, served from its origin: the one picture of the brand there is. */}
      <img src="/favicon.svg" alt="" width="48" height="48" />
      <h1 class="m-0 text-title">Calin</h1>
      <p class="m-0 max-w-md text-center text-muted">
        This address reaches Calin over your private network. Only a paired browser sees tasks here:
        pair this one with a code from a browser that is paired already.
      </p>
      <div class="w-full max-w-xl">
        <PairThisBrowser code={code} onPaired={paired} />
      </div>
    </main>
  );
}
