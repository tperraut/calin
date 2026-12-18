import type { IdleMode } from "@calin/client/gen/IdleMode";
import type { TaskPreferences } from "@calin/client/gen/TaskPreferences";
import { Choice, Field } from "../../ui/Form";

const idleLabels = {
  off: "Off",
  observe: "Observe",
  ask: "Ask every time",
  fresh: "Start fresh automatically",
} satisfies Record<IdleMode, string>;

export function TaskPreferencesFields(props: {
  value?: TaskPreferences;
  scope: "settings" | "task";
  defaults?: TaskPreferences;
  onChange: (value: TaskPreferences) => void;
}) {
  const inherit = (label?: string) =>
    props.scope === "settings"
      ? "Server default"
      : label
        ? `Use default (${label})`
        : "Use default";
  const idleDefault = () => {
    const mode = props.defaults?.idle_handoff;
    return inherit(mode === undefined ? undefined : idleLabels[mode]);
  };
  const outputDefault = () => {
    const enabled = props.defaults?.check_output;
    return inherit(enabled === undefined ? undefined : enabled ? "On" : "Off");
  };
  const output = () => props.value?.check_output;
  return (
    <>
      <Field
        label="Idle conversations"
        hint="After an hour idle with at least 100,000 context tokens, Calin can continue from a short checkpoint. Observe records eligibility only."
      >
        <Choice<IdleMode | "default">
          label="Idle conversations"
          value={props.value?.idle_handoff ?? "default"}
          options={[
            { value: "default", label: idleDefault() },
            { value: "off", label: idleLabels.off },
            { value: "observe", label: idleLabels.observe },
            { value: "ask", label: idleLabels.ask },
            { value: "fresh", label: idleLabels.fresh },
          ]}
          onChange={(value) =>
            props.onChange({
              ...props.value,
              idle_handoff: value === "default" ? undefined : value,
            })
          }
        />
      </Field>
      <Field
        label="Recoverable check output"
        hint="Save verbose workflow results up to 8 MiB per command so the agent can read them again. Files may contain secrets and stay with the task."
      >
        <Choice<"default" | "on" | "off">
          label="Recoverable check output"
          value={output() === undefined ? "default" : output() ? "on" : "off"}
          options={[
            { value: "default", label: outputDefault() },
            { value: "off", label: "Off" },
            { value: "on", label: "On" },
          ]}
          onChange={(value) =>
            props.onChange({
              ...props.value,
              check_output: value === "default" ? undefined : value === "on",
            })
          }
        />
      </Field>
    </>
  );
}
