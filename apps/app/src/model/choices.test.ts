import { describe, expect, it } from "vite-plus/test";
import { modelChoices, rankModels } from "./choices";

const models = (labels: string[]) =>
  labels.map((label) => ({ id: label.toLowerCase(), label, description: "", default: false }));
const labels = (ranked: { current: { label: string }[]; older: { label: string }[] }) => ({
  current: ranked.current.map((one) => one.label),
  older: ranked.older.map((one) => one.label),
});

const CLAUDE = [
  "Opus 5.5",
  "Fable 5.2",
  "Sonnet 5.5",
  "Haiku 5.5",
  "Fable 5.1",
  "Haiku 4.5",
  "Sonnet 5",
  "Opus 5",
  "Fable 5",
  "Opus 4.8",
  "Opus 4.7",
  "Opus 4.6",
  "Sonnet 4.6",
  "Opus 5.6",
  "Sonnet 5.6",
];

const CODEX = [
  "GPT-6.3-Astra",
  "GPT-6.2-Astra",
  "GPT-6.2-Sol",
  "GPT-6.1 Terra",
  "GPT-6.1-Sol",
  "GPT-6-Astra",
  "GPT-6-Sol",
  "GPT-6-Luna",
  "GPT-5.6-Luna",
];

describe("rankModels", () => {
  it("puts the newest of each Claude family first, strongest family first, and folds the rest", () => {
    expect(labels(rankModels(models(CLAUDE)))).toEqual({
      current: ["Fable 5.2", "Opus 5.6", "Sonnet 5.6", "Haiku 5.5"],
      older: [
        "Fable 5.1",
        "Fable 5",
        "Opus 5.5",
        "Opus 5",
        "Opus 4.8",
        "Opus 4.7",
        "Opus 4.6",
        "Sonnet 5.5",
        "Sonnet 5",
        "Sonnet 4.6",
        "Haiku 4.5",
      ],
    });
  });

  it("ranks the Codex families the same way, whatever separates their words", () => {
    expect(labels(rankModels(models(CODEX)))).toEqual({
      current: ["GPT-6.3-Astra", "GPT-6.2-Sol", "GPT-6.1 Terra", "GPT-6-Luna"],
      older: ["GPT-6.2-Astra", "GPT-6-Astra", "GPT-6.1-Sol", "GPT-6-Sol", "GPT-5.6-Luna"],
    });
  });

  it("lets a new version take its family's place with no change of code", () => {
    const ranked = labels(rankModels(models([...CLAUDE, "Fable 5.3"])));
    expect(ranked.current).toEqual(["Fable 5.3", "Opus 5.6", "Sonnet 5.6", "Haiku 5.5"]);
    expect(ranked.older.slice(0, 3)).toEqual(["Fable 5.2", "Fable 5.1", "Fable 5"]);
  });

  it("compares versions as numbers", () => {
    expect(labels(rankModels(models(["Sonnet 5.9", "Sonnet 5.10", "Opus 5", "Opus 5.1"])))).toEqual(
      { current: ["Opus 5.1", "Sonnet 5.10"], older: ["Opus 5", "Sonnet 5.9"] },
    );
  });

  it("reads a version from an id-like label, without its date", () => {
    expect(
      labels(rankModels(models(["claude-haiku-4-5-20251001", "Haiku 4.6", "claude-opus-5"]))),
    ).toEqual({ current: ["claude-opus-5", "Haiku 4.6"], older: ["claude-haiku-4-5-20251001"] });
  });

  it("does not let a suffix raise the version", () => {
    expect(labels(rankModels(models(["Opus 5.6 (1M context)", "Opus 5.7"])))).toEqual({
      current: ["Opus 5.7"],
      older: ["Opus 5.6 (1M context)"],
    });
  });

  it("keeps a model with no version in view, and lets it fold no newer version", () => {
    expect(labels(rankModels(models(["fable", "Fable 5.2", "Fable 5.3"])))).toEqual({
      current: ["Fable 5.3", "fable"],
      older: ["Fable 5.2"],
    });
  });

  it("keeps models of an unknown family after the ranked ones, in the CLI's order, never folded", () => {
    expect(labels(rankModels(models(["mock-2", "Opus 5", "gpt-6", "mock-1"])))).toEqual({
      current: ["Opus 5", "mock-2", "gpt-6", "mock-1"],
      older: [],
    });
  });
});

describe("modelChoices", () => {
  it("lists the current models, then the older ones, as choices", () => {
    const runner = {
      id: "claude",
      default: true,
      signed_in: true,
      models: models(["Opus 5", "Fable 5.2", "Opus 5.5"]),
      checked_at: 1,
      problem: null,
    };
    expect(modelChoices(runner)).toEqual([
      { value: "fable 5.2", label: "Fable 5.2" },
      { value: "opus 5.5", label: "Opus 5.5" },
      { value: "opus 5", label: "Opus 5" },
    ]);
  });
});
