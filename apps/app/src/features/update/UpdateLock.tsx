import { useBeforeLeave } from "@solidjs/router";
import { Portal } from "@solidjs/web";
import { onSettled, Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import type { UpdateLock as Lock } from "../../app/updates";
import { Button } from "../../ui/Button";
import { Icon } from "../../ui/Icon";

const STEP: Record<Lock["step"], string> = {
  downloading: "Downloading the new version…",
  installing: "Checking and installing it…",
  restarting: "Restarting Calin…",
  reloading: "The new version runs. Reloading this page…",
};

function Loader(props: { lock: Lock; onReload: () => void }) {
  let dialog: HTMLDialogElement | undefined;
  useBeforeLeave((event) => event.preventDefault());
  onSettled(() => {
    const element = dialog;
    if (element === undefined) return;
    // A modal dialog is in the browser's top layer and makes the rest of the page inert.
    element.showModal();
    const onKey = (event: KeyboardEvent) => {
      event.stopImmediatePropagation();
      if (event.key === "Escape") event.preventDefault();
    };
    // Chromium closes a dialog on a second request to close, whatever `cancel` says:
    // https://html.spec.whatwg.org/multipage/interaction.html#close-watcher-request-close
    const reopen = () => element.showModal();
    window.addEventListener("keydown", onKey, { capture: true });
    window.addEventListener("keyup", onKey, { capture: true });
    element.addEventListener("close", reopen);
    return () => {
      window.removeEventListener("keydown", onKey, { capture: true });
      window.removeEventListener("keyup", onKey, { capture: true });
      element.removeEventListener("close", reopen);
      element.close();
    };
  });
  return (
    <Portal>
      <dialog
        ref={(element) => (dialog = element)}
        aria-labelledby="update-lock-title"
        onCancel={(event) => event.preventDefault()}
        class="fixed inset-0 m-0 h-full max-h-none w-full max-w-none border-0 bg-window p-0 text-text outline-none"
      >
        <div class="flex min-h-full flex-col items-center justify-center gap-4 p-4 text-center">
          <Icon
            name="refreshUsage"
            size={40}
            class="animate-spin text-accent motion-reduce:animate-none"
          />
          <h1 id="update-lock-title" class="m-0 text-heading font-semibold">
            {props.lock.version === undefined
              ? "Updating Calin"
              : `Updating Calin to ${props.lock.version}`}
          </h1>
          <p role="status" class="m-0">
            {STEP[props.lock.step]}
          </p>
          <p class="m-0 max-w-md text-small text-muted">
            Calin cannot be used meanwhile. This page comes back by itself.
          </p>
          <Show when={props.lock.overdue}>
            <p role="alert" class="m-0 max-w-md text-question">
              This takes longer than it should. Reload the page to see whether Calin answers. If it
              does not, look at the server's log.
            </p>
            <Button variant="primary" onClick={() => props.onReload()}>
              Reload
            </Button>
          </Show>
        </div>
      </dialog>
    </Portal>
  );
}

/** Covers the page and takes every click and key while Calin is being replaced. */
export function UpdateLock() {
  const { updates } = useContext(AppDataContext);
  return (
    <Show when={updates.lock()}>
      {(lock) => <Loader lock={lock()} onReload={() => updates.reload()} />}
    </Show>
  );
}
