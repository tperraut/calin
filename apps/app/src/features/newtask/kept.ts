// What the New task page keeps in this browser beside its text (which is a draft), until the task
// starts: the options the user changed and the files staged on the server.
import type { Attachment } from "@calin/client/gen/Attachment";
import type { IdleMode } from "@calin/client/gen/IdleMode";
import type { PermissionMode } from "@calin/client/gen/PermissionMode";
import type { TaskPreferences } from "@calin/client/gen/TaskPreferences";
import { EFFORTS, PERMISSIONS } from "../../model/choices";
import type { KeptFile } from "../attach/staging";
import type { Planner } from "./planner";

/** Only what the user changed: an absent option follows the settings. */
export type NewTaskOptions = {
  role?: string;
  planner?: Planner;
  permission?: PermissionMode;
  autoResume?: boolean;
  advisor?: boolean;
  preferences?: TaskPreferences;
};

export type NewTask = { options: NewTaskOptions; files: readonly KeptFile[] };

export const EMPTY_NEW_TASK: NewTask = { options: {}, files: [] };

const IDLE_MODES: readonly IdleMode[] = ["off", "observe", "ask", "fresh"];

const recordOf = (value: unknown): Record<string, unknown> =>
  typeof value === "object" && value !== null ? { ...value } : {};
const textOf = (value: unknown) => (typeof value === "string" ? value : undefined);
const flagOf = (value: unknown) => (typeof value === "boolean" ? value : undefined);
const oneOf = <T>(known: readonly T[], value: unknown) => known.find((one) => one === value);

function parsePlanner(stored: unknown): Planner | undefined {
  const raw = recordOf(stored);
  const runner = textOf(raw.runner);
  if (runner === undefined) return undefined;
  return {
    runner,
    model: textOf(raw.model),
    effort: oneOf(
      EFFORTS.map((one) => one.value),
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
