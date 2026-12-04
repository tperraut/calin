// Settings, Appearance: the theme and the state colours. Only what exists is offered: the app has
// the dark theme (README "Colours"); the other options of the prototype are not built.
import { For } from "solid-js";
import { StateIcon } from "../../ui/StateIcon";
import { STATE_LOOK, type TaskState } from "../../ui/states";
import { Card, Choice, Field, Page } from "../../ui/Form";
import { Note } from "./controls";

const STATES = Object.keys(STATE_LOOK) as TaskState[];

/** `/settings/appearance`. */
export function AppearancePage() {
  return (
    <Page title="Appearance">
      <Card>
        <Field label="Theme">
          <Choice
            label="Theme"
            value="dark"
            options={[
              { value: "dark", label: "Dark" },
              { value: "light", label: "Light", disabled: true },
            ]}
            onChange={() => undefined}
          />
          <span class="text-small text-muted">Light comes later.</span>
        </Field>
        <Field
          label="State colours"
          hint="The same icon and colour everywhere: lists, task headers, status bar, phone."
        >
          <div class="flex flex-wrap gap-x-4 gap-y-2">
            <For each={STATES}>
              {(state) => (
                <span
                  class="inline-flex items-center gap-2"
                  style={{ color: STATE_LOOK[state].color }}
                >
                  <StateIcon state={state} />
                  {STATE_LOOK[state].label}
                </span>
              )}
            </For>
          </div>
        </Field>
        <Note>Code colours, density and text size are not built yet.</Note>
      </Card>
    </Page>
  );
}
