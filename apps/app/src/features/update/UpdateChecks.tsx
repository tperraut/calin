import type { UpdateStatus } from "@calin/client/gen/UpdateStatus";
import { Match, onSettled, Show, Switch, useContext } from "solid-js";
import { createAction } from "../../app/action";
import { AppDataContext } from "../../app/data";
import { whyNoChecks } from "../../app/updates";
import { useNow } from "../../app/useNow";
import { Button } from "../../ui/Button";
import { Card, Field } from "../../ui/Form";
import { agoOf } from "../github/model";
import { NumberInput } from "../settings/controls";
import { Problem } from "./Problem";
import { UpdateButton } from "./UpdateButton";

const MAX_MINUTES = 24 * 60;

function LastCheck(props: { status: UpdateStatus }) {
  const { updates } = useContext(AppDataContext);
  const { busy, problem, run } = createAction();
  const [now] = useNow(30_000);
  return (
    <>
      <div class="flex flex-wrap items-center gap-3">
        <Button disabled={busy()} onClick={() => run(() => updates.check())}>
          {busy() ? "Checking…" : "Check now"}
        </Button>
        <span role="status" class="text-small text-muted">
          <Show when={props.status.checked_at} fallback="Not checked since Calin started.">
            {(at) => <>Last checked {agoOf(at(), now())}.</>}
          </Show>{" "}
          <Switch>
            <Match when={props.status.available}>
              {(available) => (
                <>
                  Version {available().version} is available; {props.status.version} runs now.
                </>
              )}
            </Match>
            <Match when={props.status.checked_at !== null && props.status.check_error === null}>
              Version {props.status.version} is the latest.
            </Match>
          </Switch>
        </span>
        <UpdateButton />
      </div>
      <Show when={props.status.check_error}>
        {(error) => (
          <p role="alert" class="m-0 text-small wrap-anywhere text-error">
            The last check failed: {error()}
          </p>
        )}
      </Show>
      <Problem text={problem()} />
    </>
  );
}

/** How often Calin looks for a new version of itself, and what the last look found. */
export function UpdateChecks(props: {
  minutes: number | undefined;
  onChange: (minutes: number) => void;
}) {
  const { updates } = useContext(AppDataContext);
  onSettled(() => {
    void updates.refresh();
  });
  return (
    <Card title="Updates of Calin">
      <Field
        label="Look for a new version every"
        hint="On GitHub, when Calin starts and then this often. 0 is never, 1440 (a day) the most. Nothing installs by itself."
      >
        <NumberInput
          label="Minutes between looks for a new version"
          value={props.minutes ?? 15}
          unit="minutes"
          max={MAX_MINUTES}
          onChange={props.onChange}
        />
        <Show when={updates.status()}>
          {(status) => (
            <Show
              when={status().checks}
              fallback={<p class="m-0 text-small text-muted">{whyNoChecks(status())}</p>}
            >
              <LastCheck status={status()} />
            </Show>
          )}
        </Show>
      </Field>
    </Card>
  );
}
