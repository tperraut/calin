import { makeRunner } from "@calin/client/testing/fixtures";
import { describe, expect, it } from "vite-plus/test";
import { modelChoices, modelChoicesWithDefault } from "./choices";

const runnerOf = (labels: string[], prices: Record<string, number> = {}, id = "any") => {
  const runner = makeRunner(id, labels);
  return {
    ...runner,
    models: runner.models.map((model) => ({ ...model, output_price: prices[model.label] })),
  };
};

const split = (labels: string[], prices?: Record<string, number>, id = "claude") => {
  const choices = modelChoices(runnerOf(labels, prices, id));
  const labelsOf = (folded: boolean) =>
    choices.filter((one) => one.folded === folded).map((one) => one.label);
  expect(choices.map((one) => one.label)).toEqual([...labelsOf(false), ...labelsOf(true)]);
  return { shown: labelsOf(false), folded: labelsOf(true) };
};

const CLAUDE = [
  "Opus 5.6",
  "Fable 5.2",
  "Sonnet 5.6",
  "Haiku 5.5",
  "Opus 5.5",
  "Sonnet 5.5",
  "Fable 5.1",
  "Haiku 4.5",
  "claude-opus-5-6",
  "claude-fable-5-2",
  "claude-sonnet-5-6",
  "claude-haiku-5-5",
];
const CLAUDE_PRICES = {
  "claude-fable-5-2": 40,
  "claude-opus-5-6": 20,
  "claude-sonnet-5-6": 10,
  "claude-haiku-5-5": 0.5,
  "Fable 5.1": 50,
  "Opus 5.5": 20,
  "Sonnet 5.5": 10,
  "Haiku 4.5": 5,
};

describe("modelChoices", () => {
  it("shows the newest model of each family, dearest family first, and folds the rest", () => {
    expect(split(CLAUDE, CLAUDE_PRICES)).toEqual({
      shown: ["Fable 5.2", "Opus 5.6", "Sonnet 5.6", "Haiku 5.5"],
      folded: [
        "claude-fable-5-2",
        "Fable 5.1",
        "claude-opus-5-6",
        "Opus 5.5",
        "claude-sonnet-5-6",
        "Sonnet 5.5",
        "claude-haiku-5-5",
        "Haiku 4.5",
      ],
    });
  });

  it("gives a family it has never heard of the place its price earns", () => {
    const prices = { ...CLAUDE_PRICES, "Saga 1": 90, "Limerick 2": 15 };
    expect(split(["Limerick 2", ...CLAUDE, "Saga 1"], prices).shown).toEqual([
      "Saga 1",
      "Fable 5.2",
      "Opus 5.6",
      "Limerick 2",
      "Sonnet 5.6",
      "Haiku 5.5",
    ]);
  });

  it("puts a new version in its family's place before the catalog has its price", () => {
    const { shown, folded } = split([...CLAUDE, "Fable 6"], CLAUDE_PRICES);
    expect(shown).toEqual(["Fable 6", "Opus 5.6", "Sonnet 5.6", "Haiku 5.5"]);
    expect(folded).toContain("Fable 5.2");
  });

  it("ranks a family by its newest price, whatever an older version cost", () => {
    const prices = { "Sol 6": 10, "Sol 5": 60, "Terra 6": 12 };
    expect(split(["Sol 5", "Sol 6", "Terra 6"], prices).shown).toEqual(["Terra 6", "Sol 6"]);
  });

  it("keeps the runner's order between families with no price, after the priced ones", () => {
    const labels = ["GPT-6-Luna", "GPT-6.3-Astra", "GPT-6.1 Terra", "GPT-6.2-Astra"];
    expect(split(labels)).toEqual({
      shown: ["GPT-6-Luna", "GPT-6.3-Astra", "GPT-6.1 Terra"],
      folded: ["GPT-6.2-Astra"],
    });
    expect(split(labels, { "GPT-6.1 Terra": 5 }).shown).toEqual([
      "GPT-6.1 Terra",
      "GPT-6-Luna",
      "GPT-6.3-Astra",
    ]);
  });

  it("compares versions as numbers", () => {
    expect(split(["Sonnet 5.9", "Sonnet 5.10", "Sonnet 5"])).toEqual({
      shown: ["Sonnet 5.10"],
      folded: ["Sonnet 5.9", "Sonnet 5"],
    });
  });

  it("reads no version or family from a date or a suffix", () => {
    expect(
      split(["claude-haiku-4-5-20251001", "Haiku 4.6", "Opus 5.6 (1M context)", "opus-5-7[1m]"]),
    ).toEqual({
      shown: ["Haiku 4.6", "opus-5-7[1m]"],
      folded: ["claude-haiku-4-5-20251001", "Opus 5.6 (1M context)"],
    });
  });

  it("never folds a model with no version, or one named after its runner only", () => {
    expect(split(["fable", "Fable 5.2", "Fable 5.3"])).toEqual({
      shown: ["Fable 5.3", "fable"],
      folded: ["Fable 5.2"],
    });
    expect(split(["mock-1", "mock-2"], {}, "mock")).toEqual({
      shown: ["mock-1", "mock-2"],
      folded: [],
    });
  });

  it("keeps families apart that share a word", () => {
    expect(split(["gpt-5.1-codex-mini", "gpt-5-mini", "o4-mini", "GPT-5"]).folded).toEqual([]);
    expect(split(["Opus 5.7 preview", "Sonnet 5.7 preview", "Sonnet 5.6"]).folded).toEqual([]);
  });

  it("ranks and folds a family that carries its runner's name", () => {
    const prices = { "GPT-5.1-Codex": 10, "GPT-5.2-Codex": 10, "GPT-5-Mini": 1 };
    expect(split(["GPT-5-Mini", "GPT-5.1-Codex", "GPT-5.2-Codex"], prices, "codex")).toEqual({
      shown: ["GPT-5.2-Codex", "GPT-5-Mini"],
      folded: ["GPT-5.1-Codex"],
    });
  });

  it("joins an ID that starts with its runner's name to its family", () => {
    expect(split(["Opus 5.6", "claude-opus-5-5"], {}, "claude")).toEqual({
      shown: ["Opus 5.6"],
      folded: ["claude-opus-5-5"],
    });
  });

  it("never takes a date for a version", () => {
    expect(split(["Sol-2025-11-02", "Sol 6"])).toEqual({
      shown: ["Sol 6", "Sol-2025-11-02"],
      folded: [],
    });
    expect(split(["gpt-4-0613", "gpt-4.1-2025-04-14"])).toEqual({
      shown: ["gpt-4.1-2025-04-14"],
      folded: ["gpt-4-0613"],
    });
  });

  it("offers no models without a runner", () => {
    expect(modelChoices(undefined)).toEqual([]);
  });
});

describe("modelChoicesWithDefault", () => {
  it("puts the default before the strongest model", () => {
    const labels = modelChoicesWithDefault(runnerOf(CLAUDE, CLAUDE_PRICES), "CLI default").map(
      (one) => one.label,
    );
    expect(labels.slice(0, 2)).toEqual(["CLI default", "Fable 5.2"]);
  });
});
