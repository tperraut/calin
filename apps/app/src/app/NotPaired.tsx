// A browser that is not paired (local mode) reads Calin but cannot make an agent act, change
// settings or confirm an action (GitHub work spec, section 7.1). Where it is told so, it is also
// shown the way: Settings, This browser, which explains pairing and takes a code.
import { createSignal, useContext } from "solid-js";
import { href } from "./address";
import { AppDataContext } from "./data";

export function usePaired() {
  const { api } = useContext(AppDataContext);
  const [paired, setPaired] = createSignal(true);
  void api.getBrowser().then(
    (browser) => setPaired(browser.public || browser.paired),
    () => undefined,
  );
  return paired;
}

/** The server's refusal of a browser that is not paired (`Refusal::NotPaired` in calin-server). */
export const isNotPaired = (message: string): boolean =>
  message.toLowerCase().includes("this browser is not paired");

/** The link to the page that says how to pair this browser and takes a code. */
export function PairLink() {
  return (
    <a href={href({ view: "settings", page: "browser" })} class="text-accent">
      How to pair this browser
    </a>
  );
}
