// The words the app uses for a runner, an effort and a permission mode: one place, so a choice
// reads the same on every screen.
import type { Effort } from "@calin/client/gen/Effort";
import type { ModelInfo } from "@calin/client/gen/ModelInfo";
import type { PermissionMode } from "@calin/client/gen/PermissionMode";
import type { RunnerInfo } from "@calin/client/gen/RunnerInfo";

const RUNNER_NAMES: Readonly<Record<string, string>> = { claude: "Claude Code", codex: "Codex" };

/** A runner as the user knows it: "Claude Code", else its id. The server reports ids only. */
export const runnerLabel = (id: string): string => RUNNER_NAMES[id] ?? id;

/** Model families, strongest first. Versions are read from the labels, so a new one needs no change here. */
const FAMILIES: readonly string[] = [
  "fable",
  "opus",
  "sonnet",
  "haiku",
  "astra",
  "sol",
  "terra",
  "luna",
];

type Ranked = { family: number; version: readonly number[] };

const NEWEST: readonly number[] = [Infinity];

/** "GPT-6.1 Terra" is family terra, version 6.1; "claude-haiku-4-5-20251001" is haiku 4.5. */
const rankOf = (label: string): Ranked | undefined => {
  const plain = label.toLowerCase().replace(/\([^)]*\)/g, " ");
  const family = plain.split(/[^a-z]+/).find((word) => FAMILIES.includes(word));
  if (family === undefined) return undefined;
  const digits = plain.match(/\d+(?:[.-]\d+)*/)?.[0];
  const parts = (digits ?? "").split(/[.-]/).filter((part) => part !== "");
  const dated = parts.findIndex((part) => part.length >= 6);
  const version = (dated === -1 ? parts : parts.slice(0, dated)).map(Number);
  return {
    family: FAMILIES.indexOf(family),
    version: version.length === 0 ? NEWEST : version,
  };
};

const compareVersions = (a: readonly number[], b: readonly number[]): number => {
  for (let at = 0; at < Math.max(a.length, b.length); at += 1) {
    const difference = (a[at] ?? 0) - (b[at] ?? 0);
    if (difference !== 0) return difference;
  }
  return 0;
};

/**
 * A runner's models as the app offers them: the newest of each known family, strongest family
 * first, then every model of an unknown family in the CLI's order; the older versions apart, by
 * family, newest first.
 */
export function rankModels<M extends { label: string }>(
  models: readonly M[],
): { current: M[]; older: M[] } {
  const known = models
    .map((model) => ({ model, rank: rankOf(model.label) }))
    .filter((one): one is { model: M; rank: Ranked } => one.rank !== undefined)
    .toSorted(
      (a, b) => a.rank.family - b.rank.family || compareVersions(b.rank.version, a.rank.version),
    );
  const newest = known.filter(
    (one, at) => at === 0 || known[at - 1]?.rank.family !== one.rank.family,
  );
  return {
    current: [
      ...newest.map((one) => one.model),
      ...models.filter((model) => rankOf(model.label) === undefined),
    ],
    older: known.filter((one) => !newest.includes(one)).map((one) => one.model),
  };
}

/** The models in the order every list of them takes: the current ones, then the older ones. */
export const orderModels = <M extends { label: string }>(models: readonly M[]): M[] => {
  const { current, older } = rankModels(models);
  return [...current, ...older];
};

const asChoice = (model: ModelInfo) => ({ value: model.id, label: model.label });

/** A runner's models as choices, split as `rankModels` splits them. */
export const modelFold = (runner: RunnerInfo | undefined) => {
  const { current, older } = rankModels(runner?.models ?? []);
  return { current: current.map(asChoice), older: older.map(asChoice) };
};

export const modelChoices = (runner: RunnerInfo | undefined) =>
  orderModels(runner?.models ?? []).map(asChoice);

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
