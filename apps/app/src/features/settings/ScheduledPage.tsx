// Settings, Scheduled tasks: the automations (docs/guide.md, "Automations"): list them, run one
// now, switch one on or off, delete one, and make or edit one that fires on a schedule.
import type { Automation } from "@calin/client/gen/Automation";
import type { AutomationRequest } from "@calin/client/gen/AutomationRequest";
import type { Repo } from "@calin/client/gen/Repo";
import { createSignal, onSettled, Show, useContext } from "solid-js";
import { taskHref } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { effortChoicesWithDefault } from "../../model/choices";
import { Button } from "../../ui/Button";
import { ConfirmDialog } from "../../ui/Dialog";
import { Icon } from "../../ui/Icon";
import { IconButton } from "../../ui/IconButton";
import { Switch } from "../../ui/Switch";
import { Tooltip } from "../../ui/Tooltip";
import { agoOf } from "../github/model";
import { Page } from "../../ui/Form";
import { Note, Table } from "./controls";
import { TaskForm } from "./TaskForm";

const effortOrder = effortChoicesWithDefault().map((choice) => choice.value);
const modelName = ({ session }: Automation) => session.model ?? "Default";

const RUN_COLOR = {
  started: "var(--c-state-done)",
  skipped: "var(--c-muted)",
  failed: "var(--c-state-error)",
} as const;

/** The last run as a few words, with the session it started when there is one. */
function LastRun(props: { automation: Automation }) {
  return (
    <Show when={props.automation.last_run} fallback={<span class="text-muted">Never run</span>}>
      {(run) => (
        <span style={{ color: RUN_COLOR[run().outcome] }}>
          {run().session_id === null ? (
            <>{run().outcome === "failed" ? "Failed" : "Skipped"}</>
          ) : (
            <a href={taskHref(run().session_id ?? "")}>Started</a>
          )}
          , {agoOf(run().at)}
          <Show when={run().detail}>
            {(detail) => <span class="block text-small text-muted">{detail()}</span>}
          </Show>
        </span>
      )}
    </Show>
  );
}

/** What the server is sent to change an automation's switch: all of it as it is, but `enabled`. */
const requestOf = (automation: Automation, enabled: boolean): AutomationRequest => ({
  name: automation.name,
  enabled,
  trigger: automation.trigger,
  session: automation.session,
  auto_archive: automation.auto_archive,
  once: automation.once,
});

/** The form that is open: a new scheduled task (no automation), or that one's edit. */
type OpenForm = { automation?: Automation };

/** `/settings/scheduled`. */
export function ScheduledPage() {
  const { api, setScheduled } = useContext(AppDataContext);
  const [list, setList] = createSignal<readonly Automation[] | undefined>();
  const [repos, setRepos] = createSignal<readonly Repo[]>([]);
  const [problem, setProblem] = createSignal<string | undefined>();
  const [form, setForm] = createSignal<OpenForm | undefined>();
  const adding = () => form() !== undefined && form()?.automation === undefined;
  // The scheduled task whose run was asked for and has not answered yet.
  const [running, setRunning] = createSignal<string | undefined>();
  const reload = () =>
    api.listAutomations().then(
      (automations) => {
        setList(automations);
        setScheduled(automations.length);
      },
      (error: unknown) => setProblem(messageOf(error)),
    );
  onSettled(() => {
    void reload();
    api.listRepos().then(setRepos, () => undefined);
  });
  const repoName = (id: string) => repos().find((repo) => repo.id === id)?.name ?? id;
  const act = async (work: () => Promise<unknown>) => {
    try {
      await work();
      setProblem(undefined);
      await reload();
    } catch (error) {
      setProblem(messageOf(error));
    }
  };
  const toggle = (automation: Automation) =>
    act(() => api.putAutomation(automation.id, requestOf(automation, !automation.enabled)));
  const run = async (automation: Automation) => {
    setRunning(automation.id);
    try {
      await act(() => api.runAutomation(automation.id, {}));
    } finally {
      setRunning(undefined);
    }
  };
  // The scheduled task the dialog asks about deleting.
  const [deleting, setDeleting] = createSignal<Automation | undefined>();
  const [busy, setBusy] = createSignal(false);
  const [deleteProblem, setDeleteProblem] = createSignal<string | undefined>();
  const remove = async () => {
    const target = deleting();
    if (target === undefined) return;
    setBusy(true);
    setDeleteProblem(undefined);
    try {
      await api.deleteAutomation(target.id);
      setList((known) => known?.filter((one) => one.id !== target.id));
      setDeleting(undefined);
      void reload();
    } catch (error) {
      setDeleteProblem(`Not deleted: ${messageOf(error)}`);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Page
      title="Scheduled tasks"
      lead="Tasks that start by themselves: on a schedule, on a new issue or a new pull request."
      actions={
        <Button selected={adding()} onClick={() => setForm(adding() ? undefined : {})}>
          + New scheduled task
        </Button>
      }
    >
      <Show when={form()} keyed>
        {(open) => (
          <TaskForm
            repos={repos()}
            automation={open.automation}
            onSaved={() => void reload()}
            onClose={() => setForm(undefined)}
          />
        )}
      </Show>
      <Show when={problem()}>
        {(why) => (
          <p role="alert" class="m-0 text-error">
            {why()}
          </p>
        )}
      </Show>
      <Show when={list()}>
        {(automations) => (
          <>
            <Table
              label="Scheduled tasks"
              fluidMin={144}
              columns={[
                { head: "Task", width: "fluid", sortable: true },
                { head: "Model & effort", width: 164, sortable: true },
                { head: "When", width: 124, sortable: true },
                { head: "Repos", width: 88, sortable: true },
                { head: "Last run", width: 116, sortable: true },
                { head: "", id: "actions", width: 156 },
              ]}
              rows={automations()}
              keys={{
                Task: (automation) => automation.name,
                "Model & effort": (automation) =>
                  `${modelName(automation)} · ${effortOrder.indexOf(automation.session.effort ?? "")}`,
                When: (automation) => automation.trigger_text,
                Repos: (automation) =>
                  automation.session.repos.map((repo) => repoName(repo.repo_id)).join(", ") ||
                  undefined,
                "Last run": (automation) => automation.last_run?.at,
              }}
              cells={(automation) => ({
                Task: (
                  <span>
                    {automation.name}
                    <Show when={automation.auto_archive}>
                      <span class="ml-2 inline-flex align-middle text-muted">
                        <Tooltip text="Its tasks are archived when they finish">
                          <Icon name="archive" label="Its tasks are archived when they finish" />
                        </Tooltip>
                      </span>
                    </Show>
                    <Show when={!automation.enabled}>
                      <span class="block text-small text-question">
                        Off
                        {automation.disabled_reason === null
                          ? ""
                          : `: ${automation.disabled_reason}`}
                      </span>
                    </Show>
                  </span>
                ),
                "Model & effort": (
                  <span class="wrap-anywhere">
                    {modelName(automation)} · {automation.session.effort ?? "Default"}
                  </span>
                ),
                When: (
                  <span class="text-muted">
                    {automation.trigger_text}
                    {automation.once ? " · once" : ""}
                  </span>
                ),
                Repos: (
                  <span class="font-code text-mono text-muted">
                    {automation.session.repos.map((repo) => repoName(repo.repo_id)).join(", ") ||
                      "none"}
                  </span>
                ),
                "Last run": <LastRun automation={automation} />,
                actions: (
                  <span class="flex flex-wrap items-center gap-2">
                    <Switch
                      label={`Switch ${automation.name} ${automation.enabled ? "off" : "on"}`}
                      checked={automation.enabled}
                      onChange={() => void toggle(automation)}
                    />
                    <IconButton
                      icon="play"
                      label={`Run ${automation.name} now`}
                      tooltip="Run it now"
                      variant="boxed"
                      busy={running() === automation.id}
                      disabled={running() !== undefined}
                      onClick={() => void run(automation)}
                    />
                    <Show when={automation.trigger.kind === "schedule"}>
                      <IconButton
                        icon="edit"
                        label={`Edit ${automation.name}`}
                        tooltip="Edit the scheduled task"
                        variant="boxed"
                        onClick={() => setForm({ automation })}
                      />
                    </Show>
                    <IconButton
                      icon="delete"
                      label={`Delete ${automation.name}`}
                      tooltip="Delete the scheduled task"
                      variant="boxed"
                      onClick={() => {
                        setDeleteProblem(undefined);
                        setDeleting(automation);
                      }}
                    />
                  </span>
                ),
              })}
            />
            <Show when={automations().length === 0}>
              <Note>No scheduled task yet.</Note>
            </Show>
          </>
        )}
      </Show>
      <ConfirmDialog
        open={deleting() !== undefined}
        title={`Delete “${deleting()?.name ?? ""}”?`}
        confirm="Delete the scheduled task"
        busy={busy()}
        problem={deleteProblem()}
        onConfirm={() => void remove()}
        onClose={() => setDeleting(undefined)}
      >
        <p class="m-0 text-muted">
          It starts no task any more, and its run history goes with it. The tasks it already started
          stay.
        </p>
      </ConfirmDialog>
    </Page>
  );
}
