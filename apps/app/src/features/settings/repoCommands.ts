// A repo's setup, checks and clean commands as Settings edits them, and the values a proposal
// compares (workspace spec, section 6, "Repo commands").
import type { Repo } from "@calin/client/gen/Repo";
import type { RepoCommandKey } from "@calin/client/gen/RepoCommandKey";
import type { RepoCommands } from "@calin/client/gen/RepoCommands";

/** The editor's text: one check per line. */
export type CommandsDraft = { setup: string; checks: string; clean: string };

export const draftOf = (repo: Repo): CommandsDraft => ({
  setup: repo.setup ?? "",
  checks: repo.checks.join("\n"),
  clean: repo.clean ?? "",
});

const filled = (text: string): string | null => (text.trim() === "" ? null : text.trim());

/** What the server is sent: blank commands and blank check lines are left out. */
export const commandsOf = (draft: CommandsDraft): RepoCommands => ({
  setup: filled(draft.setup),
  checks: draft.checks
    .split("\n")
    .map((line) => line.trim())
    .filter((line) => line !== ""),
  clean: filled(draft.clean),
});

/** The repo's value for `key` today, as a proposal's value is: a list. */
export function currentOf(repo: Repo, key: RepoCommandKey): string[] {
  if (key === "checks") return [...repo.checks];
  const value = repo[key];
  return value === null ? [] : [value];
}

/** A value to show: its commands one per line, or "none". */
export const commandsText = (value: readonly string[]): string =>
  value.length === 0 ? "none" : value.join("\n");
