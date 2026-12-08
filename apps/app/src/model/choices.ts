// The words the app uses for a runner, an effort and a permission mode: one place, so a choice
// reads the same on every screen.
import type { Effort } from "@calin/client/gen/Effort";
import type { PermissionMode } from "@calin/client/gen/PermissionMode";

const RUNNER_NAMES: Readonly<Record<string, string>> = { claude: "Claude Code", codex: "Codex" };

/** A runner as the user knows it: "Claude Code", else its id. The server reports ids only. */
export const runnerLabel = (id: string): string => RUNNER_NAMES[id] ?? id;

/** The server's efforts, from the lightest, as the prototype writes them. */
export const EFFORTS: readonly { value: Effort; label: string }[] = [
  { value: "low", label: "low" },
  { value: "medium", label: "medium" },
  { value: "high", label: "high" },
  { value: "xhigh", label: "xhigh" },
];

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

/** What a task does when it waits on a usage limit (integrations spec, section 1). */
export const LIMIT_BEHAVIOURS: readonly {
  value: "continue" | "wait";
  label: string;
  hint: string;
}[] = [
  {
    value: "continue",
    label: "Continue when usage is back",
    hint: "Calin resumes the task by itself once the limit has reset.",
  },
  { value: "wait", label: "Wait for me", hint: "The task stays paused until you resume it." },
];
