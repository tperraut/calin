// What the New task page keeps in this browser beside its text (which is a draft), until the task
// starts: the options the user changed and the files staged on the server.
import type { Attachment } from "@calin/client/gen/Attachment";
import type { IdleMode } from "@calin/client/gen/IdleMode";
import type { PermissionMode } from "@calin/client/gen/PermissionMode";
import type { TaskPreferences } from "@calin/client/gen/TaskPreferences";
import { effortChoicesWithDefault, PERMISSIONS } from "../../model/choices";
import type { KeptFile } from "../attach/staging";
import type { PlannerChoice } from "./planner";

/** Only what the user changed: an absent option follows the settings. */
export type NewTaskOptions = {
  role?: string;
  planner?: PlannerChoice;
  permission?: PermissionMode;
  autoResume?: boolean;
  advisor?: boolean;
  preferences?: TaskPreferences;
};

export type NewTask = { options: NewTaskOptions; files: readonly KeptFile[] };

export const EMPTY_NEW_TASK: NewTask = { options: {}, files: [] };

const unlessSent = <T>(sent: T, now: T) => (now === sent ? undefined : now);

/** What the user chose for the next task while the one started with `sent` was still starting. */
export function chosenSince(sent: NewTaskOptions, now: NewTaskOptions): NewTaskOptions {
  return {
    role: unlessSent(sent.role, now.role),
    planner: {
      runner: unlessSent(sent.planner?.runner, now.planner?.runner),
      model: unlessSent(sent.planner?.model, now.planner?.model),
      effort: unlessSent(sent.planner?.effort, now.planner?.effort),
    },
    permission: unlessSent(sent.permission, now.permission),
    autoResume: unlessSent(sent.autoResume, now.autoResume),
    advisor: unlessSent(sent.advisor, now.advisor),
    preferences: {
      idle_handoff: unlessSent(sent.preferences?.idle_handoff, now.preferences?.idle_handoff),
      check_output: unlessSent(sent.preferences?.check_output, now.preferences?.check_output),
    },
  };
}

const IDLE_MODES: readonly IdleMode[] = ["off", "observe", "ask", "fresh"];

const recordOf = (value: unknown): Record<string, unknown> =>
  typeof value === "object" && value !== null ? { ...value } : {};
const textOf = (value: unknown) => (typeof value === "string" ? value : undefined);
const flagOf = (value: unknown) => (typeof value === "boolean" ? value : undefined);
const oneOf = <T>(known: readonly T[], value: unknown) => known.find((one) => one === value);

function parsePlanner(stored: unknown): PlannerChoice {
  const raw = recordOf(stored);
  return {
    runner: textOf(raw.runner),
    model: textOf(raw.model),
    effort: oneOf(
      effortChoicesWithDefault().map((one) => one.value),
      raw.effort,
    ),
  };
}

function parseAttachment(stored: unknown): Attachment | undefined {
  const { id, name, content_type, size } = recordOf(stored);
  return typeof id === "string" &&
    typeof name === "string" &&
    typeof content_type === "string" &&
    typeof size === "number"
    ? { id, name, content_type, size }
    : undefined;
}

function parseFiles(stored: unknown): KeptFile[] {
  if (!Array.isArray(stored)) return [];
  return stored.flatMap((one: unknown) => {
    const { at, attachment } = recordOf(one);
    const parsed = parseAttachment(attachment);
    return typeof at === "number" && parsed !== undefined ? [{ at, attachment: parsed }] : [];
  });
}

/** What is stored, checked field by field: it may come from another build. */
export function parseNewTask(stored: unknown): NewTask {
  const raw = recordOf(stored);
  const options = recordOf(raw.options);
  const preferences = recordOf(options.preferences);
  return {
    options: {
      role: textOf(options.role),
      planner: parsePlanner(options.planner),
      permission: oneOf(
        PERMISSIONS.map((one) => one.value),
        options.permission,
      ),
      autoResume: flagOf(options.autoResume),
      advisor: flagOf(options.advisor),
      preferences: {
        idle_handoff: oneOf(IDLE_MODES, preferences.idle_handoff),
        check_output: flagOf(preferences.check_output),
      },
    },
    files: parseFiles(raw.files),
  };
}
