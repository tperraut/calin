// Settings, Doctor: what Calin needs on this machine, and what to do where something is wrong.
import { For, onSettled, Show, useContext } from "solid-js";
import { copyText } from "../../app/clipboard";
import { AppDataContext } from "../../app/data";
import { GcloudPanel } from "../../app/GcloudSignIn";
import { memoryTip } from "../../app/memory";
import { Button } from "../../ui/Button";
import { Icon } from "../../ui/Icon";
import { StateIcon } from "../../ui/StateIcon";
import { agoOf } from "../github/model";
import { Card, Page } from "../../ui/Form";
import { doctorOf, type Check, type CheckLevel } from "./doctor";

const LEVEL_STATE = {
  ok: "done",
  warning: "question",
  error: "error",
  checking: "working",
} as const;

/** A check's icon: the task states' icons, so a tick, a question mark and a cross mean the same. */
function LevelIcon(props: { level: CheckLevel }) {
  return (
    <Show
      when={props.level !== "unknown" && LEVEL_STATE[props.level]}
      fallback={
        <span class="inline-flex flex-none text-muted">
          <Icon name="question" size={16} label="Not checked" />
        </span>
      }
    >
      {(state) => <StateIcon state={state()} />}
    </Show>
  );
}

function CheckRow(props: { check: Check }) {
  const { gcloud } = useContext(AppDataContext);
  const copy = (command: string) => void copyText(command);
  return (
    <div
      class={[
        "flex flex-wrap items-start gap-3 border-t border-line px-4 py-3 first:border-t-0",
        props.check.level === "warning" || props.check.level === "error"
          ? "bg-selected"
          : undefined,
      ]}
    >
      <span class="flex h-5 items-center">
        <LevelIcon level={props.check.level} />
      </span>
      <div class="min-w-0 flex-1">
        <div class="font-medium">{props.check.name}</div>
        <div class="text-muted">{props.check.result}</div>
        <Show when={props.check.fix}>{(fix) => <div class="mt-1">{fix()}</div>}</Show>
        <Show when={props.check.command}>
          {(command) => <div class="mt-1 font-code text-mono">{command()}</div>}
        </Show>
      </div>
      <Show when={props.check.command}>
        {(command) => (
          <Button size="small" onClick={() => copy(command())}>
            Copy command
          </Button>
        )}
      </Show>
      <Show when={props.check.action === "gcloud-sign-in"}>
        <Show
          when={gcloud.waiting()}
          fallback={
            <Button size="small" onClick={() => void gcloud.signIn()}>
              Sign in
            </Button>
          }
        >
          <div class="basis-full">
            <GcloudPanel />
          </div>
        </Show>
      </Show>
    </div>
  );
}

/** What this page and the server use in memory, in full words; absent before the first read. */
function MemoryRow() {
  const { memory } = useContext(AppDataContext);
  return (
    <Show when={memory.server() !== undefined || memory.web() !== undefined}>
      <div class="flex items-start gap-3 border-t border-line px-4 py-3" data-memory-row="">
        <span class="flex h-5 items-center text-muted">
          <Icon name="memory" />
        </span>
        <div class="min-w-0 flex-1">
          <div class="font-medium">Memory</div>
          <div class="text-muted">{memoryTip(memory.web(), memory.server())}</div>
        </div>
      </div>
    </Show>
  );
}

/** `/settings/doctor`. */
export function DoctorPage() {
  const { api } = useContext(AppDataContext);
  const doctor = doctorOf(api);
  onSettled(() => {
    void doctor.run();
  });
  return (
    <Page
      title="Doctor"
      lead="Checks what Calin needs on this machine, and says what to fix."
      actions={
        <>
          <Show when={doctor.checkedAt()}>
            {(at) => <span class="text-muted">Checked {agoOf(at())}</span>}
          </Show>
          <Button disabled={doctor.busy()} onClick={() => void doctor.run()}>
            Check again
          </Button>
        </>
      }
    >
      <Show when={doctor.checks()} fallback={<p class="m-0 text-muted">Checking…</p>}>
        {(checks) => (
          <Card title="Checks">
            <For each={checks()}>{(check) => <CheckRow check={check} />}</For>
            <MemoryRow />
          </Card>
        )}
      </Show>
    </Page>
  );
}
