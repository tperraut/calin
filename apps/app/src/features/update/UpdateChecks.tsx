import type { UpdateStatus } from "@calin/client/gen/UpdateStatus";
import { Match, onSettled, Show, Switch, useContext } from "solid-js";
import { createAction } from "../../app/action";
import { AppDataContext } from "../../app/data";
import { useNow } from "../../app/useNow";
import { Button } from "../../ui/Button";
import { Card, Choice, Field } from "../../ui/Form";
import { agoOf } from "../github/model";
import { Problem } from "./Problem";
import { UpdateButton } from "./UpdateButton";

const INTERVALS = [
  { value: "60", label: "Every hour" },
  { value: "360", label: "Every 6 hours" },
  { value: "1440", label: "Every day" },
  { value: "0", label: "Never" },
];

/** The offered intervals, with the one set by hand when it is none of them. */
const intervalsWith = (minutes: number) =>
  INTERVALS.some((one) => one.value === String(minutes))
    ? INTERVALS
    : [{ value: String(minutes), label: `Every ${minutes} min` }, ...INTERVALS];

function LastCheck(props: { status: UpdateStatus }) {
  const { updates } = useContext(AppDataContext);
  const { busy, problem, run } = createAction();
  const [now] = useNow(30_000);
  return (
    <>
      <div class="flex flex-wrap items-center gap-3">
        <Button disabled={busy()} onClick={() => run(updates.check)}>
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
  const minutes = () => props.minutes ?? 60;
  return (
    <Card title="Updates of Calin">
      <Field
        label="Look for a new version"
        hint="On GitHub, when Calin starts and then this often. Nothing installs by itself."
      >
        <Choice
          label="Look for a new version"
          value={String(minutes())}
          options={intervalsWith(minutes())}
          onChange={(value) => props.onChange(Number(value))}
        />
        <Show when={updates.status()}>
          {(status) => (
            <Show
              when={status().checks}
              fallback={
                <p class="m-0 text-small text-muted">
                  {status().version === "dev"
                    ? "This Calin never looks: it is a build of your own (dev), not a release."
                    : "This Calin does not look: it is a dry run."}
                </p>
              }
            >
              <LastCheck status={status()} />
            </Show>
          )}
        </Show>
      </Field>
    </Card>
  );
}
