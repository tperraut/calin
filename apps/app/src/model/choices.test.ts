import { makeRunner } from "@calin/client/testing/fixtures";
import { describe, expect, it } from "vite-plus/test";
import { claude } from "../test/runners";
import { modelChoices } from "./choices";

describe("modelChoices", () => {
  it("keeps new families, aliases and pinned IDs in catalog order", () => {
    expect(modelChoices(claude)).toEqual([
      { value: "nova", label: "Nova 1" },
      { value: "opus", label: "Opus 5.6" },
      { value: "claude-opus-5-6", label: "claude-opus-5-6" },
      { value: "claude-opus-4-8", label: "Opus 4.8" },
    ]);
  });

  it("keeps Codex order across families and versions", () => {
    const ids = ["GPT-6-Luna", "GPT-6-Astra", "GPT-6.3-Astra"];
    expect(modelChoices(makeRunner("codex", ids))).toEqual(
      ids.map((id) => ({ value: id, label: id })),
    );
  });

  it("offers no models without a runner", () => {
    expect(modelChoices(undefined)).toEqual([]);
  });
});
