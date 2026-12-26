import { makeRunner } from "@calin/client/testing/fixtures";

export const claude = {
  ...makeRunner("claude", [], true),
  models: [
    { id: "nova", label: "Nova 1", description: "", default: false },
    { id: "opus", label: "Opus 5.6", description: "", default: true },
    { id: "claude-opus-5-6", label: "claude-opus-5-6", description: "", default: false },
    { id: "claude-opus-4-8", label: "Opus 4.8", description: "", default: false },
  ],
};

export const claudeLabels = claude.models.map((model) => model.label);
