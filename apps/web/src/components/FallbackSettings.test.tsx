import { createSignal, flush } from "solid-js";
import { afterEach, describe, expect, it } from "vite-plus/test";
import type { Fallback } from "@calin/client/gen/Fallback";
import type { RunnerInfo } from "@calin/client/gen/RunnerInfo";
import { choose, click, control, find, findByText, mount, unmountAll } from "../test/render";
import { FallbackSettings } from "./FallbackSettings";

afterEach(unmountAll);

const runner = (id: string, models: string[]): RunnerInfo => ({
  id,
  default: false,
  signed_in: true,
  models: models.map((model) => ({ id: model, label: model, description: "", default: false })),
  checked_at: null,
  problem: null,
});

function setup(initial: Fallback) {
  const [value, setValue] = createSignal<Fallback>(initial);
  const host = mount(() => (
    <FallbackSettings
      runners={[runner("claude", ["opus", "sonnet"]), runner("codex", ["gpt-6"])]}
      value={value()}
      onChange={setValue}
    />
  ));
  const rows = (): string[] =>
    [...host.querySelectorAll('ol[aria-label="Fallback order"] li')].map(
      (row) => row.querySelector(".font-mono")?.textContent ?? "",
    );
  return { host, value, rows };
}

describe("FallbackSettings", () => {
  it("is off and empty by default, and the switch turns it on", async () => {
    const { host, value } = setup({ enabled: false, order: [] });
    expect(host.textContent).toContain("No fallback yet.");
    const toggle = find<HTMLInputElement>(host, 'input[role="switch"]');
    expect(toggle.checked).toBe(false);
    await click(toggle);
    expect(value().enabled).toBe(true);
  });

  it("adds pairs once, in order, with the runner's own models", async () => {
    const { host, rows } = setup({ enabled: true, order: [] });
    choose(control<HTMLSelectElement>(host, "Runner"), "codex");
    choose(control<HTMLSelectElement>(host, "Model"), "gpt-6");
    await click(findByText(host, "button", "Add"));
    choose(control<HTMLSelectElement>(host, "Runner"), "claude");
    await click(findByText(host, "button", "Add"));
    await click(findByText(host, "button", "Add"));
    expect(rows()).toEqual(["codex · gpt-6", "claude · default"]);
  });

  it("moves rows by their buttons and by Alt+Up and Alt+Down, and removes them", async () => {
    const order = [
      { runner: "codex", model: "gpt-6" },
      { runner: "claude", model: "sonnet" },
      { runner: "claude", model: null },
    ];
    const { host, rows, value } = setup({ enabled: true, order });
    const up = find<HTMLButtonElement>(host, 'button[aria-label="Move codex · gpt-6 up"]');
    expect(up.disabled).toBe(true);
    await click(find(host, 'button[aria-label="Move codex · gpt-6 down"]'));
    expect(rows()).toEqual(["claude · sonnet", "codex · gpt-6", "claude · default"]);

    const last = find<HTMLButtonElement>(host, 'button[aria-label="Remove claude · default"]');
    last.focus();
    last.dispatchEvent(
      new KeyboardEvent("keydown", { key: "ArrowUp", altKey: true, bubbles: true }),
    );
    flush();
    expect(rows()).toEqual(["claude · sonnet", "claude · default", "codex · gpt-6"]);
    // Without Alt the arrows do nothing.
    last.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }));
    flush();
    expect(rows()).toHaveLength(3);

    await click(find(host, 'button[aria-label="Remove claude · sonnet"]'));
    expect(value().order).toEqual([
      { runner: "claude", model: null },
      { runner: "codex", model: "gpt-6" },
    ]);
  });
});
