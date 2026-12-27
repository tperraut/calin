// The words the app uses for a runner, an effort and a permission mode: one place, so a choice
// reads the same on every screen.
import type { Effort } from "@calin/client/gen/Effort";
import type { PermissionMode } from "@calin/client/gen/PermissionMode";
import type { RunnerInfo } from "@calin/client/gen/RunnerInfo";

const RUNNER_NAMES: Readonly<Record<string, string>> = { claude: "Claude Code", codex: "Codex" };

/** A runner as the user knows it: "Claude Code", else its id. The server reports ids only. */
export const runnerLabel = (id: string): string => RUNNER_NAMES[id] ?? id;

export const runnerChoices = (runners: readonly RunnerInfo[]) =>
  runners.map(({ id }) => ({ value: id, label: runnerLabel(id) }));

export const modelChoices = (runner: RunnerInfo | undefined) =>
  (runner?.models ?? []).map((model) => ({ value: model.id, label: model.label }));

export const modelChoicesWithDefault = (
  runner: RunnerInfo | undefined,
  defaultLabel = "Default",
) => [{ value: "", label: defaultLabel }, ...modelChoices(runner)];

/** The server's efforts, from the lightest, as the prototype writes them. */
export const EFFORTS: readonly { value: Effort; label: string }[] = [
  { value: "low", label: "low" },
  { value: "medium", label: "medium" },
  { value: "high", label: "high" },
  { value: "xhigh", label: "xhigh" },
];

export const effortChoicesWithDefault = (
  label = "Default",
): { value: Effort | ""; label: string }[] => [{ value: "", label }, ...EFFORTS];

/** The permission modes of docs/guide.md ("Permissions"), with what each leaves to the user. */
export const PERMISSIONS: readonly { value: PermissionMode; label: string; hint: string }[] = [
  { value: "ask", label: "Ask", hint: "Every tool call waits for you." },
  {
    value: "accept_edits",
    label: "Accept edits",
    hint: "Commands wait for you; file edits inside the repos are allowed.",
  },
  { value: "autonomous", label: "Autonomous", hint: "Nothing waits for you." },
];
