// The words the app uses for a runner, an effort and a permission mode: one place, so a choice
// reads the same on every screen.
import type { Effort } from "@calin/client/gen/Effort";
import type { ModelInfo } from "@calin/client/gen/ModelInfo";
import type { PermissionMode } from "@calin/client/gen/PermissionMode";
import type { RunnerInfo } from "@calin/client/gen/RunnerInfo";

const RUNNER_NAMES: Readonly<Record<string, string>> = { claude: "Claude Code", codex: "Codex" };

/** A runner as the user knows it: "Claude Code", else its id. The server reports ids only. */
export const runnerLabel = (id: string): string => RUNNER_NAMES[id] ?? id;

export const runnerChoices = (runners: readonly RunnerInfo[]) =>
  runners.map(({ id }) => ({ value: id, label: runnerLabel(id) }));

type Version = readonly number[];

const compareVersions = (a: Version, b: Version): number => {
  for (let at = 0; at < Math.max(a.length, b.length); at += 1) {
    const difference = (a[at] ?? 0) - (b[at] ?? 0);
    if (difference !== 0) return difference;
  }
  return 0;
};

const DATES = /\d{4,}(?:[.-]\d{1,2})*/g;
const BRACKETED = /\([^)]*\)|\[[^\]]*\]/g;

const familyAndVersion = (label: string, runnerId: string) => {
  const plain = label.toLowerCase().replace(BRACKETED, " ").replace(DATES, " ");
  const words = plain.match(/[a-z]+/g) ?? [];
  return {
    family: (words[0] === runnerId ? words.slice(1) : words).join(" "),
    version: plain
      .match(/\d+(?:[.-]\d+)*/)?.[0]
      .split(/[.-]/)
      .map(Number),
  };
};

type Versioned = { model: ModelInfo; version: Version };

/** The newest version comes first; the price catalog may not know it, or its alias, yet. */
const priceOf = (family: readonly Versioned[]): number =>
  family.find(({ model }) => model.output_price !== undefined)?.model.output_price ?? 0;

export type ModelChoice = { value: string; label: string; folded: boolean };

/** The runner's models in the order of docs/guide.md ("Model"): the folded ones come last. */
export const modelChoices = (runner: RunnerInfo | undefined): ModelChoice[] => {
  const families = new Map<string, Versioned[]>();
  const others: ModelInfo[] = [];
  for (const model of runner?.models ?? []) {
    const { family, version } = familyAndVersion(model.label, runner?.id ?? "");
    if (family === "" || version === undefined) others.push(model);
    else families.set(family, [...(families.get(family) ?? []), { model, version }]);
  }
  const ranked = [...families.values()]
    .map((family) => family.toSorted((a, b) => compareVersions(b.version, a.version)))
    .toSorted((a, b) => priceOf(b) - priceOf(a))
    .map((family) => family.map(({ model }) => model));
  const choice = (folded: boolean) => (model: ModelInfo) => ({
    value: model.id,
    label: model.label,
    folded,
  });
  return [
    ...[...ranked.flatMap((family) => family.slice(0, 1)), ...others].map(choice(false)),
    ...ranked.flatMap((family) => family.slice(1)).map(choice(true)),
  ];
};

export const modelChoicesWithDefault = (
  runner: RunnerInfo | undefined,
  defaultLabel = "Default",
): ModelChoice[] => [{ value: "", label: defaultLabel, folded: false }, ...modelChoices(runner)];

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
