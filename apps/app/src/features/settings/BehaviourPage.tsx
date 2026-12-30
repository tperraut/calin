// Settings, Behaviour: what a new task does by default, how often Calin reads GitHub, and how often
// it looks for a new version of itself.
import { Show } from "solid-js";
import { Card, Choice, Field, Page } from "../../ui/Form";
import { Check } from "../../ui/Check";
import { NumberInput, SaveBar, TextInput, WhenLoaded } from "./controls";
import { PERMISSIONS } from "../../model/choices";
import { ProjectReading } from "./ProjectReading";
import { useSettingsStore } from "./store";
import { UpdateChecks } from "../update";
import { TaskPreferencesFields } from "../newtask/TaskPreferencesFields";

/** `/settings/behaviour`. */
export function BehaviourPage() {
  const store = useSettingsStore();
  return (
    <Page title="Behaviour">
      <WhenLoaded store={store}>
        {(settings) => (
          <>
            <Card title="New tasks">
              <Field
                label="Default permissions"
                hint={
                  PERMISSIONS.find((one) => one.value === settings().default_permission_mode)
                    ?.hint ?? "For tasks that name none."
                }
              >
                <Choice
                  label="Default permissions"
                  value={settings().default_permission_mode}
                  options={PERMISSIONS}
                  onChange={(value) => store.edit({ default_permission_mode: value })}
                />
                <Show when={settings().default_permission_mode === "autonomous"}>
                  <span class="text-small text-muted">
                    On Codex, Autonomous is full access to the machine as you.
                  </span>
                </Show>
              </Field>
              <Field
                label="Tasks at once"
                hint="More wait in the queue, oldest first. Their agents do not count."
              >
                <NumberInput
                  label="Tasks running at once"
                  value={settings().max_parallel ?? 4}
                  unit="tasks"
                  onChange={(max_parallel) => store.edit({ max_parallel })}
                />
              </Field>
            </Card>
            <Card title="Conversations and checks">
              <p class="m-0 text-small text-muted">
                Changes apply to tasks that use defaults. Server defaults follow the launch
                environment and are off unless enabled.
              </p>
              <TaskPreferencesFields
                scope="settings"
                value={settings().task_preferences}
                onChange={(task_preferences) => store.edit({ task_preferences })}
              />
            </Card>
            <Card title="GitHub">
              <Field
                label="Read GitHub again every"
                hint="Pull requests and CI runs of linked tasks, and the GitHub page. 0 turns the background reads off; the page still keeps what it read for 2 minutes. Never in dry run."
              >
                <NumberInput
                  label="Minutes between GitHub reads"
                  value={settings().github_refresh_minutes ?? 5}
                  unit="minutes"
                  onChange={(github_refresh_minutes) => store.edit({ github_refresh_minutes })}
                />
              </Field>
              <Field
                label="GitHub project"
                hint="owner/number or its link. Without one, nothing of projects shows."
              >
                <TextInput
                  label="GitHub project"
                  placeholder="owner/1"
                  value={settings().github_project ?? ""}
                  onInput={(value) =>
                    store.edit({ github_project: value.trim() === "" ? undefined : value })
                  }
                />
                <Show when={settings().github_project}>
                  <ProjectReading saved={store.notice()?.kind === "saved"} />
                </Show>
                <Check
                  label="Move the project's items when a task's pull request opens or merges"
                  checked={settings().project_auto_move === true}
                  onChange={(project_auto_move) => store.edit({ project_auto_move })}
                />
              </Field>
            </Card>
            <UpdateChecks
              minutes={settings().update_check_minutes}
              onChange={(update_check_minutes) => store.edit({ update_check_minutes })}
            />
            <SaveBar store={store} />
          </>
        )}
      </WhenLoaded>
    </Page>
  );
}
