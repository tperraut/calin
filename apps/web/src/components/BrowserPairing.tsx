import { createSignal, createUniqueId, Match, onSettled, Show, Switch, useContext } from "solid-js";
import type { BrowserStatus } from "@calin/client/gen/BrowserStatus";
import type { PairingCode } from "@calin/client/gen/PairingCode";
import { errorMessage } from "../lib/errors";
import { absoluteTime } from "../lib/format";
import { createRequest } from "../lib/request";
import { onFormSubmit } from "../lib/submit";
import { AppContext } from "../state/app";

/**
 * Settings → This browser, in local mode: whether this browser may confirm what an agent must
 * not do by itself (merge, comment, delete…; GitHub work spec, section 7), a code to pair
 * another browser, and the field to pair this one with a code.
 */
export function BrowserPairing() {
  const app = useContext(AppContext);
  const [status, setStatus] = createSignal<BrowserStatus>();
  const [failure, setFailure] = createSignal<string>();
  const load = () =>
    app.browserStatus().then(
      (loaded) => {
        setFailure(undefined);
        setStatus(loaded);
      },
      (error: unknown) => setFailure(errorMessage(error)),
    );
  onSettled(() => void load());
  return (
    <Show when={status()?.public !== true}>
      <section
        aria-labelledby="browser-pairing"
        class="flex flex-col gap-2 border-t border-line pt-4 text-sm"
        data-part="browser-pairing"
      >
        <h2 id="browser-pairing" class="font-medium">
          This browser
        </h2>
        <Switch>
          <Match when={failure()}>
            {(message) => (
              <p role="alert" class="wrap-break-word text-tone-danger">
                {message()}
              </p>
            )}
          </Match>
          <Match when={status()?.paired === true}>
            <PairedHere />
          </Match>
          <Match when={status()?.paired === false}>
            <PairWithCode onPaired={() => void load()} />
          </Match>
        </Switch>
      </section>
    </Show>
  );
}

function PairedHere() {
  const app = useContext(AppContext);
  const [code, setCode] = createSignal<PairingCode>();
  const make = createRequest(async () => {
    setCode(await app.newPairingCode());
  });
  return (
    <>
      <p class="text-muted">
        Paired: merges, comments, deletions and the other actions an agent must not take by itself
        are confirmed from here.
      </p>
      <Show
        when={code()}
        fallback={
          <button
            type="button"
            class="btn self-start"
            disabled={make.busy()}
            onClick={() => void make.run()}
          >
            Pair another browser
          </button>
        }
      >
        {(made) => (
          <p>
            In the other browser, open Settings and type{" "}
            <span class="font-mono text-base font-medium tracking-widest" data-part="pairing-code">
              {made().code}
            </span>
            . Good once, until {absoluteTime(made().expires_at)}.
          </p>
        )}
      </Show>
      <Show when={make.error()}>
        {(message) => (
          <p role="alert" class="wrap-break-word text-tone-danger">
            {message()}
          </p>
        )}
      </Show>
    </>
  );
}

function PairWithCode(props: { onPaired: () => void }) {
  const app = useContext(AppContext);
  const id = createUniqueId();
  const hint = createUniqueId();
  const [typed, setTyped] = createSignal("");
  const pair = createRequest(async () => {
    await app.pairBrowser(typed());
    setTyped("");
    props.onPaired();
  });
  return (
    <form class="flex flex-col gap-2" onSubmit={onFormSubmit(() => pair.run())}>
      <p id={hint} class="text-muted">
        Not paired: this browser cannot merge, comment, close, re-run or delete. Another browser
        that is paired gives a code in its Settings.
      </p>
      <label for={id} class="font-medium">
        Pairing code
      </label>
      <div class="flex flex-wrap items-center gap-2">
        <input
          id={id}
          class="field h-11 w-40 px-3 font-mono uppercase lg:h-9"
          autocomplete="off"
          autocapitalize="characters"
          spellcheck={false}
          aria-describedby={hint}
          value={typed()}
          onInput={(event) => setTyped(event.currentTarget.value)}
        />
        <button type="submit" class="btn" disabled={pair.busy() || typed().trim() === ""}>
          Pair this browser
        </button>
      </div>
      <Show when={pair.error()}>
        {(message) => (
          <p role="alert" class="wrap-break-word text-tone-danger">
            {message()}
          </p>
        )}
      </Show>
    </form>
  );
}
