import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { conflict } from "../test/fakes";
import { click, findByText, mount, unmountAll } from "../test/render";
import { HoldBar, limitText } from "./HoldBar";

afterEach(unmountAll);

const NOW = new Date(2026, 10, 29, 15, 0).getTime();
const window = {
  name: "five_hour",
  used: 1,
  resets_at: new Date(2026, 10, 29, 18, 0).getTime(),
  refused: true,
};

describe("HoldBar", () => {
  it("says which window is spent and until when", () => {
    expect(limitText("claude", window, NOW)).toBe(
      "claude's 5-hour window is spent; it resets at 18:00.",
    );
    expect(limitText("codex", { ...window, resets_at: null }, NOW)).toBe(
      "codex's 5-hour window is spent.",
    );
    expect(limitText("codex", undefined, NOW)).toBe("codex's plan is out for now.");
  });

  it("shows only while the session waits on a limit, and resumes on a click", async () => {
    const onResume = vi.fn(() => Promise.resolve());
    const host = mount(() => (
      <>
        <HoldBar reason="question" runner="claude" window={window} now={NOW} onResume={onResume} />
        <HoldBar reason="limit" runner="claude" window={window} now={NOW} onResume={onResume} />
      </>
    ));
    expect(host.querySelectorAll('[data-part="hold"]')).toHaveLength(1);
    expect(host.textContent).toContain("Plan limit reached.");
    await click(findByText(host, "button", "Resume"));
    expect(onResume).toHaveBeenCalledOnce();
  });

  it("shows the server's refusal", async () => {
    const host = mount(() => (
      <HoldBar
        reason="limit"
        runner="claude"
        window={undefined}
        now={NOW}
        onResume={() => Promise.reject(conflict("the session does not wait on a usage limit"))}
      />
    ));
    await click(findByText(host, "button", "Resume"));
    expect(host.textContent).toContain("does not wait on a usage limit");
  });
});
