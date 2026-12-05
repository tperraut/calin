// `/pair`: where a pairing link lands (GitHub work spec, section 7). The code comes in the
// fragment; it leaves the address as the page opens, and pairs only when the user presses Pair.
import type { BrowserStatus } from "@calin/client/gen/BrowserStatus";
import { useNavigate } from "@solidjs/router";
import { createSignal, Match, onSettled, Switch, useContext } from "solid-js";
import { href } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { Button } from "../../ui/Button";
import { Failure } from "../../ui/Failure";
import { Card, Page } from "../../ui/Form";
import { Note } from "../settings/controls";
import { codeFromFragment } from "./model";
import { PairThisBrowser } from "./PairThisBrowser";

/** `/pair` and `/pair#code=…`. */
export function PairPage() {
  const { api } = useContext(AppDataContext);
  const navigate = useNavigate();
  // Read once, before the address loses it: neither Back nor a reload shows the code again.
  const code = codeFromFragment(window.location.hash);
  const [status, setStatus] = createSignal<BrowserStatus | undefined>();
  const [problem, setProblem] = createSignal<string | undefined>();
  const home = href({ view: "inbox" });
  onSettled(() => {
    if (window.location.hash !== "") navigate(href({ view: "pair" }), { replace: true });
    api.getBrowser().then(setStatus, (error: unknown) => setProblem(messageOf(error)));
  });
  return (
    <Page title="Pair this browser" width="narrow">
      <Failure message={problem()} />
      <Switch>
        <Match when={status()?.public === true}>
          <Card title="This browser">
            <Note>
              Signed in. With sign-in, every browser signs in on its own: there is nothing to pair,
              and the link was not used.
            </Note>
          </Card>
          <div>
            <Button href={home}>Go to tasks</Button>
          </div>
        </Match>
        <Match when={status()?.paired === true}>
          <Card title="This browser">
            <Note>This browser is paired with Calin already: the link was not used.</Note>
          </Card>
          <div>
            <Button variant="primary" href={home}>
              Go to tasks
            </Button>
          </div>
        </Match>
        <Match when={status() !== undefined}>
          <PairThisBrowser code={code} onPaired={() => navigate(home, { replace: true })} />
        </Match>
      </Switch>
    </Page>
  );
}
