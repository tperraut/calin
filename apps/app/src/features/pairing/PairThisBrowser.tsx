import { createSignal, Show, untrack, useContext } from "solid-js";
import { createAction } from "../../app/action";
import { AppDataContext } from "../../app/data";
import { Button } from "../../ui/Button";
import { Failure } from "../../ui/Failure";
import { Card, Field } from "../../ui/Form";
import { TextInput } from "../settings/controls";

/**
 * What pairing this browser does, and the code to pair it with: from a pairing link (`code`) or
 * typed. Nothing is sent until the user presses Pair (GitHub work spec, section 7).
 */
export function PairThisBrowser(props: { code?: string; onPaired: () => void }) {
  const { api, socket } = useContext(AppDataContext);
  const action = createAction();
  const [typed, setTyped] = createSignal(untrack(() => props.code ?? ""));
  const pair = () =>
    action.run(async () => {
      await api.pairBrowser(typed().trim());
      // The event socket was refused without the key the pairing just gave.
      socket.reconnectNow();
      props.onPaired();
    });
  return (
    <Card title="Pair this browser">
      <div class="flex flex-col gap-2 p-4">
        <p class="m-0 font-medium">
          With Calin at <span class="font-code">{window.location.host}</span>
        </p>
        <p class="m-0">
          A paired browser starts tasks, answers agents, changes settings, and confirms merges,
          comments and deletions. Pair only a browser you use, with a code you made yourself.
        </p>
        <p class="m-0 text-muted">
          Nothing happens until you press Pair. A code works once, a few minutes after it was made.
        </p>
      </div>
      <Show when={props.code === undefined}>
        <Field label="Get a code" hint="From a browser that is paired already.">
          <p class="m-0">
            There, open Settings, This browser, and press Make a pairing link. Scan its QR code with
            this device's camera, open its link here, or type its code below.
          </p>
        </Field>
      </Show>
      <Field label="Pairing code" hint="Letters and digits; case and dashes do not matter.">
        <form
          class="flex flex-wrap items-center gap-2"
          onSubmit={(event) => {
            event.preventDefault();
            pair();
          }}
        >
          <div class="w-48 flex-none">
            <TextInput
              label="Pairing code"
              value={typed()}
              onInput={setTyped}
              placeholder="ABCD-2345"
              mono
            />
          </div>
          <Button type="submit" variant="primary" disabled={action.busy() || typed().trim() === ""}>
            Pair this browser
          </Button>
        </form>
        <Failure message={action.problem()} />
      </Field>
    </Card>
  );
}
