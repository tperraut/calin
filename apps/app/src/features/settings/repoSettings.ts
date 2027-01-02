// A repo's branches and commands as Settings edits them, and the values a proposal compares
// (workspace spec, section 6, "A repo's branches" and "Repo commands").
import type { Repo } from "@calin/client/gen/Repo";
import type { RepoCommandKey } from "@calin/client/gen/RepoCommandKey";
import type { RepoSettings } from "@calin/client/gen/RepoSettings";

/** The editor's text: "" for a branch that is not set, one check per line. */
export type RepoDraft = Record<keyof RepoSettings, string>;

/** Starts on what `repos.yaml` declares, or, for a repo it does not, on its clone's default branch. */
export const draftOf = (repo: Repo): RepoDraft => ({
  default_branch: (repo.declared ? repo.declared_default_branch : repo.default_branch) ?? "",
  dev_branch: repo.dev_branch ?? "",
  prod_branch: repo.prod_branch ?? "",
  setup: repo.setup ?? "",
  checks: repo.checks.join("\n"),
  clean: repo.clean ?? "",
});

/** The edits made after `saved` was sent. */
export const editedSince = (saved: Partial<RepoDraft>, now: Partial<RepoDraft>) =>
  Object.fromEntries(
    Object.entries(now).filter(([key, text]) => saved[key as keyof RepoDraft] !== text),
  ) as Partial<RepoDraft>;

/** What the server is sent: only what was edited, as the rest may have changed since. */
export function settingsOf({ checks, ...texts }: Partial<RepoDraft>): RepoSettings {
  if (checks === undefined) return texts;
  const lines = checks.split("\n").map((line) => line.trim());
  return { ...texts, checks: lines.filter((line) => line !== "") };
}

/** The repo's value for `key` today, as a proposal's value is: a list. */
export function currentOf(repo: Repo, key: RepoCommandKey): string[] {
  if (key === "checks") return [...repo.checks];
  const value = repo[key];
  return value === null ? [] : [value];
}

/** A value to show: its commands one per line, or "none". */
export const commandsText = (value: readonly string[]): string =>
  value.length === 0 ? "none" : value.join("\n");
