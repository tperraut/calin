// Settings, Scheduled tasks: the automations (docs/guide.md, "Automations"): list them, run one
// now, switch one on or off, delete one, and make a new one that fires on a schedule.
import type { Automation } from "@calin/client/gen/Automation";
import type { AutomationRequest } from "@calin/client/gen/AutomationRequest";
import type { CronPreview } from "@calin/client/gen/CronPreview";
import type { PermissionMode } from "@calin/client/gen/PermissionMode";
import type { Repo } from "@calin/client/gen/Repo";
import { createSignal, For, onSettled, Show, useContext } from "solid-js";
import { taskHref } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { Button } from "../../ui/Button";
import { ConfirmDialog } from "../../ui/Dialog";
import { IconButton } from "../../ui/IconButton";
import { agoOf } from "../github/model";
import { Card, Choice, Field, Page } from "../../ui/Form";
import { Note, Table, TextArea, TextInput } from "./controls";
import { PERMISSIONS } from "../../model/choices";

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

// A schedule fires with nobody there to answer, so only these two modes are allowed.
const UNATTENDED = PERMISSIONS.filter((one) => one.value !== "ask");

/** The form of a new scheduled task. */
function NewTask(props: {
  repos: readonly Repo[];
  onCreated: (created: Automation) => void;
  onClose: () => void;
}) {
  const { api } = useContext(AppDataContext);
  const [name, setName] = createSignal("");
  const [cron, setCron] = createSignal("0 2 * * *");
  const [prompt, setPrompt] = createSignal("");
  const [repoIds, setRepoIds] = createSignal<readonly string[]>([]);
  const [mode, setMode] = createSignal<PermissionMode>("accept_edits");
  const [preview, setPreview] = createSignal<CronPreview | undefined>();
  const [problem, setProblem] = createSignal<string | undefined>();
  const [busy, setBusy] = createSignal(false);
  const check = () => {
    api.previewCron(cron()).then(setPreview, (error: unknown) => setProblem(messageOf(error)));
  };
  const create = async () => {
    const body: AutomationRequest = {
      name: name().trim(),
      enabled: true,
      trigger: { kind: "schedule", cron: cron().trim() },
      session: {
        prompt: prompt(),
        workflow: null,
        repos: repoIds().map((repo_id) => ({ repo_id })),
        runner: null,
        model: null,
        permission_mode: mode(),
      },
    };
    setBusy(true);
    try {
      props.onCreated(await api.createAutomation(body));
      props.onClose();
    } catch (error) {
      setProblem(`Not created: ${messageOf(error)}`);
    } finally {
      setBusy(false);
    }
  };
  const toggleRepo = (id: string) =>
    setRepoIds((known) =>
      known.includes(id) ? known.filter((one) => one !== id) : [...known, id],
    );
  return (
    <Card title="New scheduled task">
      <Field label="Name">
        <TextInput label="Name of the scheduled task" value={name()} onInput={setName} />
      </Field>
      <Field label="When" hint="Five fields, in the server's local time. No @daily, no seconds.">
        <TextInput
          label="Schedule as a cron expression"
          mono
          value={cron()}
          onInput={(value) => {
            setCron(value);
            setPreview(undefined);
          }}
        />
        <div class="flex flex-wrap items-center gap-2">
          <Button size="small" onClick={check}>
            Check the schedule
          </Button>
          <Show when={preview()}>
            {(shown) => (
              <span class={shown().problem === null ? "text-muted" : "text-error"}>
                {shown().problem ?? shown().text}
              </span>
            )}
          </Show>
        </div>
      </Field>
      <Field label="Prompt" hint="What the task is asked. {{date}} is today's date.">
        <TextArea label="Prompt" rows={4} value={prompt()} onInput={setPrompt} />
      </Field>
      <Field label="Repos">
        <div role="group" aria-label="Repos" class="flex flex-wrap gap-2">
          <For each={props.repos}>
            {(repo) => (
              <Button selected={repoIds().includes(repo.id)} onClick={() => toggleRepo(repo.id)}>
                {repo.name}
              </Button>
            )}
          </For>
          <Show when={props.repos.length === 0}>
            <span class="text-muted">No repo yet.</span>
          </Show>
        </div>
      </Field>
      <Field label="Permissions" hint="Nobody is there to answer, so it cannot ask.">
        <Choice label="Permissions" value={mode()} options={UNATTENDED} onChange={setMode} />
      </Field>
      <div class="flex flex-wrap items-center gap-3 border-t border-line px-4 py-3">
        <Button
          variant="primary"
          disabled={busy() || name().trim() === "" || prompt().trim() === ""}
          onClick={() => void create()}
        >
          Create
        </Button>
        <Button onClick={props.onClose}>Cancel</Button>
        <Show when={problem()}>
          {(why) => (
            <span role="alert" class="min-w-0 text-small text-error">
              {why()}
            </span>
          )}
        </Show>
      </div>
    </Card>
  );
}

/** `/settings/scheduled`. */
export function ScheduledPage() {
  const { api, setScheduled } = useContext(AppDataContext);
  const [list, setList] = createSignal<readonly Automation[] | undefined>();
  const [repos, setRepos] = createSignal<readonly Repo[]>([]);
  const [problem, setProblem] = createSignal<string | undefined>();
  const [adding, setAdding] = createSignal(false);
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
    act(() =>
      api.putAutomation(automation.id, {
        name: automation.name,
        enabled: !automation.enabled,
        trigger: automation.trigger,
        session: automation.session,
      }),
    );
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
        <Button selected={adding()} onClick={() => setAdding(!adding())}>
          + New scheduled task
        </Button>
      }
    >
      <Show when={adding()}>
        <NewTask repos={repos()} onCreated={() => void reload()} onClose={() => setAdding(false)} />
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
              columns={[
                { head: "Task", width: "fluid", sortable: true },
                { head: "When", width: 144, sortable: true },
                { head: "Repos", width: 112, sortable: true },
                { head: "Last run", width: 160, sortable: true },
                { head: "", id: "actions", width: 200 },
              ]}
              rows={automations()}
              keys={{
                Task: (automation) => automation.name,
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
                When: <span class="text-muted">{automation.trigger_text}</span>,
                Repos: (
                  <span class="font-code text-mono text-muted">
                    {automation.session.repos.map((repo) => repoName(repo.repo_id)).join(", ") ||
                      "none"}
                  </span>
                ),
                "Last run": <LastRun automation={automation} />,
                actions: (
                  <span class="flex flex-wrap items-center gap-2">
                    <Button
                      size="small"
                      onClick={() => void act(() => api.runAutomation(automation.id, {}))}
                    >
                      Run now
                    </Button>
                    <Button size="small" onClick={() => void toggle(automation)}>
                      {automation.enabled ? "Switch off" : "Switch on"}
                    </Button>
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
