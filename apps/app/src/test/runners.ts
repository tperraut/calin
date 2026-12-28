import { makeRunner } from "@calin/client/testing/fixtures";

const model = (id: string, label: string, output_price?: number) => ({
  id,
  label,
  description: "",
  default: id === "opus",
  output_price,
});

export const claude = {
  ...makeRunner("claude", [], true),
  models: [
    model("nova", "Nova 1", 5),
    model("opus", "Opus 5.6"),
    model("claude-opus-5-6", "claude-opus-5-6", 20),
    model("claude-opus-4-8", "Opus 4.8", 25),
  ],
};

export const claudeShown = ["Opus 5.6", "Nova 1"];
export const claudeFolded = ["claude-opus-5-6", "Opus 4.8"];
