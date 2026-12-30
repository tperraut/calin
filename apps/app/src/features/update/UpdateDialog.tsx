import type { AvailableUpdate } from "@calin/client/gen/AvailableUpdate";
import type { ManualUpdate } from "@calin/client/gen/ManualUpdate";
import type { UpdateStatus } from "@calin/client/gen/UpdateStatus";
import { counted } from "@calin/client/words";
import { Show, useContext } from "solid-js";
import { createAction } from "../../app/action";
import { AppDataContext } from "../../app/data";
import { failureTitle } from "../../app/updates";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";
import { CodeBlock } from "../flow/Markdown";
import { PullMarkdown } from "../github/PullMarkdown";
import { Problem } from "./Problem";

const NOTICE = "m-0 rounded-box border px-3 py-2";

function RunningTasks(props: { count: number }) {
  return (
    <p role="status" class={[NOTICE, "border-question"]}>
      <strong class="font-semibold text-question">
        {counted(props.count, "task is still running.", "tasks are still running.")}
      </strong>{" "}
      {props.count === 1
        ? "The update stops it, even if it is queued or waits for you, and it can show as failed. Send it a message afterwards to continue it."
        : "The update stops them, even those queued or waiting for you, and they can show as failed. Send each one a message afterwards to continue it."}
    </p>
  );
}

function ByHand(props: { manual: ManualUpdate }) {
  return (
    <div class="flex flex-col gap-2">
      <p class={[NOTICE, "border-line"]}>
        Calin cannot install this update itself. {props.manual.reason}
      </p>
      <Show when={props.manual.commands.length > 0}>
        <p class="m-0">Run these commands on the server's machine, in one shell:</p>
        <CodeBlock text={props.manual.commands.join("\n")} lang="sh" />
      </Show>
    </div>
  );
}

function Offer(props: { status: UpdateStatus; available: AvailableUpdate }) {
  const { updates } = useContext(AppDataContext);
  const { busy, problem, run } = createAction();
  const title = () => `Update Calin to ${props.available.version}`;
  const close = () => {
    if (!busy()) updates.closeDialog();
  };
  return (
    <Dialog open label={title()} onClose={close} class="max-w-2xl!">
      <div class="flex flex-col gap-1">
        <h2 class="m-0 text-title font-semibold">{title()}</h2>
        <p class="m-0 text-small text-muted">
          Version {props.status.version} runs now.{" "}
          <a
            href={props.available.url}
            target="_blank"
            rel="noopener noreferrer"
            class="text-accent"
          >
            See the release on GitHub
          </a>
        </p>
      </div>
      <Show when={props.status.failure}>
        {(failure) => (
          <p class={[NOTICE, "border-error wrap-anywhere"]}>
            {failureTitle(failure(), props.status.version)}{" "}
            <span class="text-error">{failure().message}</span>
          </p>
        )}
      </Show>
      <Show when={props.status.running_tasks > 0}>
        <RunningTasks count={props.status.running_tasks} />
      </Show>
      <Show when={props.available.manual}>{(manual) => <ByHand manual={manual()} />}</Show>
      <section
        aria-label="Release notes"
        tabindex={0}
        class="min-h-24 overflow-x-hidden overflow-y-auto rounded-box border border-line bg-panel px-4 py-3"
      >
        <Show
          when={props.available.notes.trim()}
          fallback={<p class="m-0 text-muted">This release has no notes.</p>}
        >
          {(notes) => <PullMarkdown text={notes()} />}
        </Show>
      </section>
      <Show when={props.available.manual === null}>
        <p class="m-0 text-small text-muted">
          Every open tab of Calin reloads. Save what you have in the file editor first.
        </p>
      </Show>
      <Problem text={problem()} />
      <div class="flex flex-wrap justify-end gap-2">
        <Button disabled={busy()} onClick={close}>
          {props.available.manual === null ? "Cancel" : "Close"}
        </Button>
        <Show when={props.available.manual === null}>
          <Button
            variant="primary"
            disabled={busy()}
            onClick={() => run(() => updates.apply(props.available.version))}
          >
            {busy() ? "Starting…" : "Update"}
          </Button>
        </Show>
      </div>
    </Dialog>
  );
}

/** What the update brings and stops, before it is confirmed (releases and updates spec, section 6). */
export function UpdateDialog() {
  const { updates } = useContext(AppDataContext);
  const offer = () => {
    const status = updates.status();
    if (!updates.dialogOpen() || status === undefined || status.available === null)
      return undefined;
    return { status, available: status.available };
  };
  return (
    <Show when={offer()}>
      {(shown) => <Offer status={shown().status} available={shown().available} />}
    </Show>
  );
}
