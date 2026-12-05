// Settings, This browser (`/settings/browser`): whether this browser is paired with Calin (local
// mode), a pairing link with its QR code for another browser, and, when it is not paired, the
// code field that pairs it (GitHub work spec, section 7).
import type { BrowserStatus } from "@calin/client/gen/BrowserStatus";
import type { PairingCode } from "@calin/client/gen/PairingCode";
import { createSignal, Match, onSettled, Show, Switch, useContext } from "solid-js";
import { createAction } from "../../app/action";
import { copyText } from "../../app/clipboard";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { Button } from "../../ui/Button";
import { Failure } from "../../ui/Failure";
import { Card, Field, Page } from "../../ui/Form";
import { Icon } from "../../ui/Icon";
import { Note } from "../settings/controls";
import { untilOf } from "../settings/model";
import { groupedCode, isLoopbackHost, pairingLink } from "./model";
import { PairThisBrowser } from "./PairThisBrowser";
import { QrCode } from "./QrCode";

/** `/settings/browser`. */
export function BrowserPage() {
  const { api } = useContext(AppDataContext);
  const [status, setStatus] = createSignal<BrowserStatus | undefined>();
  const [problem, setProblem] = createSignal<string | undefined>();
  const load = () =>
    api.getBrowser().then(
      (read) => {
        setStatus(read);
        setProblem(undefined);
      },
      (error: unknown) => setProblem(messageOf(error)),
    );
  onSettled(() => void load());
  return (
    <Page
      title="This browser"
      lead="Which browsers may make agents act and confirm actions on this Calin."
    >
      <Failure message={problem()} />
      <Switch>
        <Match when={status()?.public === true}>
          <Card title="This browser">
            <Note>
              Signed in. With sign-in, every browser signs in on its own: there is nothing to pair.
            </Note>
          </Card>
        </Match>
        <Match when={status()?.paired === true}>
          <Card title="This browser">
            <Field label="Status">
              <p class="m-0">
                <span class="text-done">Paired.</span> It starts tasks, answers agents, changes
                settings, and confirms merges, comments and deletions.
              </p>
            </Field>
          </Card>
          <PairAnother />
          <Card title="Paired browsers">
            <Note>
              The list of paired browsers, and unpairing one, are not available yet: the server has
              no route for them. To unpair every browser, stop Calin, delete browsers.json in its
              data directory and start it again; the first browser to open it pairs.
            </Note>
          </Card>
        </Match>
        <Match when={status() !== undefined}>
          <Card title="This browser">
            <Field label="Status">
              <p class="m-0">
                <span class="text-question">Not paired.</span> It reads Calin, but cannot start
                tasks, answer agents, change settings or confirm actions.
              </p>
            </Field>
          </Card>
          <PairThisBrowser onPaired={() => void load()} />
        </Match>
      </Switch>
    </Page>
  );
}

/** A pairing code for another browser, as a QR code, a link and text, until it expires. */
function PairAnother() {
  const { api } = useContext(AppDataContext);
  const action = createAction();
  const [code, setCode] = createSignal<PairingCode | undefined>();
  const [copied, setCopied] = createSignal<string | undefined>();
  // The expiry counts down; the clock moves every ten seconds.
  const [now, setNow] = createSignal(Date.now());
  onSettled(() => {
    const timer = setInterval(() => setNow(Date.now()), 10_000);
    return () => clearInterval(timer);
  });
  const make = () =>
    action.run(async () => {
      const made = await api.newPairingCode();
      setCopied(undefined);
      setNow(Date.now());
      setCode(made);
    });
  const open = (): PairingCode | undefined => {
    const made = code();
    return made !== undefined && made.expires_at > now() ? made : undefined;
  };
  const link = (made: PairingCode) => pairingLink(window.location.origin, made.code);
  const copy = async (made: PairingCode) =>
    setCopied((await copyText(link(made))) ? "Copied." : "This browser did not let the page copy.");
  return (
    <Card title="Pair another browser">
      <Note>
        Another browser, on a phone or in another profile, pairs with a code that works once and for
        a few minutes. Make one here, then scan the QR code or open the link in the other browser,
        and press Pair there.
      </Note>
      <Show
        when={open()}
        fallback={
          <Field
            label="Pairing link"
            hint={code() === undefined ? undefined : "The last code expired."}
          >
            <div>
              <Button variant="primary" disabled={action.busy()} onClick={make}>
                Make a pairing link
              </Button>
            </div>
            <Failure message={action.problem()} />
          </Field>
        }
      >
        {(made) => (
          <>
            <Field label="Scan" hint="With the other device's camera.">
              <QrCode text={link(made())} label="QR code of the pairing link" />
            </Field>
            <Field label="Or open the link" hint="In the other browser.">
              <code class="break-all font-code text-mono" data-part="pairing-link">
                {link(made())}
              </code>
              <div class="flex flex-wrap items-center gap-3">
                <Button size="small" onClick={() => void copy(made())}>
                  <Icon name="copy" size={16} />
                  Copy link
                </Button>
                <Show when={copied()}>
                  {(said) => (
                    <span role="status" class="text-small text-muted">
                      {said()}
                    </span>
                  )}
                </Show>
              </div>
            </Field>
            <Field label="Or type the code" hint="In the other browser: Settings, This browser.">
              <span
                class="font-code text-heading font-semibold tracking-widest"
                data-part="pairing-code"
              >
                {groupedCode(made().code)}
              </span>
            </Field>
            <Field label="Expires" hint="A code works once.">
              <p class="m-0">{untilOf(made().expires_at, now())}</p>
              <div>
                <Button disabled={action.busy()} onClick={make}>
                  Make a new one
                </Button>
              </div>
              <Failure message={action.problem()} />
            </Field>
            <Show when={isLoopbackHost(window.location.hostname)}>
              <LoopbackNote />
            </Show>
          </>
        )}
      </Show>
    </Card>
  );
}

/** A link to a loopback address opens on the device that follows it, never on this computer. */
function LoopbackNote() {
  const { host, hostname, port } = window.location;
  return (
    <Field label="On a phone" hint="This link names this computer only.">
      <p class="m-0 text-question" role="note">
        {host} is an address of this computer: a phone that opens the link reaches itself, not
        Calin. Open the link in another browser on this computer, or on a device with a tunnel to
        this computer on the same address and port.
      </p>
      <Show when={port !== ""}>
        <code class="break-all font-code text-mono">
          ssh -N -L {port}:{hostname}:{port} you@this-computer
        </code>
      </Show>
      <p class="m-0 text-muted">
        In local mode Calin answers on this computer only. To use it from other devices, run it
        behind a reverse proxy with sign-in (README, Running on a server).
      </p>
    </Field>
  );
}
