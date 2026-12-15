import { createSignal, Show, useContext } from "solid-js";
import { Button } from "../ui/Button";
import { IconButton } from "../ui/IconButton";
import { Popover } from "../ui/Popover";
import type { Placement } from "../ui/place";
import { AppDataContext } from "./data";
import { isGoogleLoginUrl } from "./gcloud";

/** What a sign-in that waits needs from the user: the link, and in remote mode the code. */
export function GcloudPanel() {
  const { gcloud } = useContext(AppDataContext);
  const login = () => gcloud.status()?.login ?? undefined;
  const [code, setCode] = createSignal("");
  return (
    <div class="flex flex-col gap-2" data-part="gcloud-panel">
      <p class="m-0">Waiting for the Google sign-in…</p>
      <Show when={login()?.url}>
        {(url) => (
          <Show when={isGoogleLoginUrl(url())}>
            <a
              href={url()}
              target="_blank"
              rel="noopener noreferrer"
              class="inline-flex min-h-11 items-center desk:min-h-0"
            >
              Open the sign-in page
            </a>
          </Show>
        )}
      </Show>
      <Show when={login()?.needs_code}>
        <form
          class="flex gap-2"
          onSubmit={(event) => {
            event.preventDefault();
            if (code().trim() === "") return;
            void gcloud.sendCode(code());
            setCode("");
          }}
        >
          <input
            aria-label="Verification code"
            placeholder="Verification code"
            autocomplete="off"
            value={code()}
            onInput={(event) => setCode(event.currentTarget.value)}
            class="min-h-11 min-w-0 flex-1 rounded-box border border-line bg-window px-3 text-body text-text placeholder:text-muted desk:min-h-8"
          />
          <Button type="submit" size="small" disabled={code().trim() === ""}>
            Send
          </Button>
        </form>
      </Show>
      <div>
        <Button size="small" onClick={() => void gcloud.cancel()}>
          Cancel
        </Button>
      </div>
    </div>
  );
}

/**
 * The Google Cloud button: signed out it starts `gcloud auth login` on the server, and while that
 * waits it opens a card over it with what the user has to do. Nothing shows without `gcloud`.
 */
export function GcloudButton(props: { placement: Placement }) {
  const { gcloud, toasts } = useContext(AppDataContext);
  const [closed, setClosed] = createSignal(false);
  let anchor: HTMLSpanElement | undefined;
  const status = () => gcloud.status();
  const account = () => status()?.account ?? "your account";
  const signedIn = () => status()?.signed_in === true;
  const label = () =>
    signedIn() ? `Google Cloud: signed in as ${account()}` : "Sign in to Google Cloud";
  const press = () => {
    setClosed(false);
    if (gcloud.waiting()) return;
    if (signedIn())
      toasts.show({ tone: "done", text: `Google Cloud is signed in as ${account()}`, lines: [] });
    else void gcloud.signIn();
  };
  return (
    <Show when={status()?.installed}>
      <span ref={(element) => (anchor = element)} class="inline-flex" data-part="gcloud">
        <IconButton
          icon="googleCloud"
          label={label()}
          tooltipPlacement={props.placement === "above" ? "above" : "below"}
          onClick={press}
        >
          <Show when={!signedIn()}>
            <span
              aria-hidden="true"
              data-part="gcloud-warning"
              class="absolute right-0.5 top-0.5 size-2 rounded-full bg-question"
            />
          </Show>
        </IconButton>
      </span>
      <Popover
        open={gcloud.waiting() && !closed()}
        anchor={anchor}
        placement={props.placement}
        label="Google Cloud sign-in"
        onClose={() => setClosed(true)}
      >
        <GcloudPanel />
      </Popover>
    </Show>
  );
}
