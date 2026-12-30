// The form of a scheduled task, new or edited: what it is asked, in which repos, when, and what
// becomes of the tasks it starts.
import type { Automation } from "@calin/client/gen/Automation";
import type { AutomationRequest } from "@calin/client/gen/AutomationRequest";
import type { Effort } from "@calin/client/gen/Effort";
import type { PermissionMode } from "@calin/client/gen/PermissionMode";
import type { Repo } from "@calin/client/gen/Repo";
import { createMemo, createSignal, For, Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import {
  effortChoicesWithDefault,
  modelChoicesWithDefault,
  PERMISSIONS,
  runnerChoices,
} from "../../model/choices";
import { Button } from "../../ui/Button";
import { Check } from "../../ui/Check";
import { Card, Choice, Field } from "../../ui/Form";
import { realRunners, useRunners } from "../setup/machine";
import { TextArea, TextInput } from "./controls";
import { SaveButton, SaveForm } from "./saveKey";
import { choiceOf, cronOf, EVERY_DAY_AT_TWO, type Schedule } from "./schedule";
import { createCronPreview, isAccepted, ScheduleChooser } from "./ScheduleChooser";

// A schedule fires with nobody there to answer, so only these two modes are allowed.
const UNATTENDED = PERMISSIONS.filter((one) => one.value !== "ask");

type Option = { value: string; label: string };

function withSaved(value: string, options: Option[]) {
  return options.some((one) => one.value === value)
    ? options
    : [...options, { value, label: value }];
}

/** The form of a new scheduled task, or, given `automation`, of that one: it is saved over it. */
export function TaskForm(props: {
  repos: readonly Repo[];
  automation?: Automation;
  onSaved: () => void;
  onClose: () => void;
}) {
  const { api, health } = useContext(AppDataContext);
  const editing = props.automation;
  const runners = useRunners();
  const tools = createMemo(() => realRunners(runners(), health()));
  const [runner, setRunner] = createSignal(editing?.session.runner ?? "");
  const [model, setModel] = createSignal(editing?.session.model ?? "");
  const [effort, setEffort] = createSignal<Effort | "">(editing?.session.effort ?? "");
  const tool = () => tools().find((one) => one.id === runner());
  const [name, setName] = createSignal(editing?.name ?? "");
  const [schedule, setSchedule] = createSignal<Schedule>(
    editing?.trigger.kind === "schedule" ? choiceOf(editing.trigger.cron) : EVERY_DAY_AT_TWO,
  );
  const [prompt, setPrompt] = createSignal(editing?.session.prompt ?? "");
  const [repoIds, setRepoIds] = createSignal<readonly string[]>(
    editing?.session.repos.map((repo) => repo.repo_id) ?? [],
  );
  const [mode, setMode] = createSignal<PermissionMode>(
    editing?.session.permission_mode ?? "accept_edits",
  );
  const [autoArchive, setAutoArchive] = createSignal(editing?.auto_archive ?? false);
  const [once, setOnce] = createSignal(editing?.once ?? false);
  const [problem, setProblem] = createSignal<string | undefined>();
  const [busy, setBusy] = createSignal(false);
  const cron = createMemo(() => cronOf(schedule()));
  const preview = createCronPreview(cron);
  const save = async () => {
    const session = {
      prompt: prompt(),
      workflow: editing?.session.workflow ?? null,
      repos: repoIds().map(
        (repo_id) => editing?.session.repos.find((one) => one.repo_id === repo_id) ?? { repo_id },
      ),
      runner: runner() || null,
      model: model() || null,
      effort: effort() || undefined,
      permission_mode: mode(),
    };
    const body: AutomationRequest = {
      name: name().trim(),
      enabled: editing?.enabled ?? true,
      trigger: { kind: "schedule", cron: cron() },
      session,
      auto_archive: autoArchive(),
      once: once(),
    };
    setBusy(true);
    try {
      await (editing === undefined
        ? api.createAutomation(body)
        : api.putAutomation(editing.id, body));
      props.onSaved();
      props.onClose();
    } catch (error) {
      setProblem(`Not saved: ${messageOf(error)}`);
    } finally {
      setBusy(false);
    }
  };
  const toggleRepo = (id: string) =>
    setRepoIds((known) =>
      known.includes(id) ? known.filter((one) => one !== id) : [...known, id],
    );
  return (
    <SaveForm>
      <Card title={editing === undefined ? "New scheduled task" : "Edit scheduled task"}>
        <Field label="Name">
          <TextInput label="Name of the scheduled task" value={name()} onInput={setName} />
        </Field>
        <Field label="When">
          <ScheduleChooser value={schedule()} onChange={setSchedule} preview={preview()} />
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
        <Field label="Tool" hint="Choose a tool to see its models.">
          <Choice
            label="Tool"
            wrap
            value={runner()}
            options={withSaved(runner(), [
              { value: "", label: "Default" },
              ...runnerChoices(tools()),
            ])}
            onChange={(id) => {
              if (id !== runner()) {
                setModel("");
                setEffort("");
              }
              setRunner(id);
            }}
          />
        </Field>
        <Field label="Model">
          <Choice
            label="Model"
            wrap
            value={model()}
            options={withSaved(model(), modelChoicesWithDefault(tool()))}
            onChange={setModel}
          />
        </Field>
        <Field label="Effort">
          <Choice<Effort | "">
            label="Effort"
            value={effort()}
            options={effortChoicesWithDefault()}
            onChange={setEffort}
          />
        </Field>
        <Field label="Permissions" hint="Nobody is there to answer, so it cannot ask.">
          <Choice label="Permissions" value={mode()} options={UNATTENDED} onChange={setMode} />
        </Field>
        <Field label="Options">
          <Check
            label="Archive its tasks when they finish"
            checked={autoArchive()}
            onChange={setAutoArchive}
          />
          <Check label="Run once, then switch off" checked={once()} onChange={setOnce} />
        </Field>
        <div class="flex flex-wrap items-center gap-3 border-t border-line px-4 py-3">
          <SaveButton
            disabled={
              busy() || name().trim() === "" || prompt().trim() === "" || !isAccepted(preview())
            }
            onSave={() => void save()}
          >
            {editing === undefined ? "Create" : "Save"}
          </SaveButton>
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
    </SaveForm>
  );
}
