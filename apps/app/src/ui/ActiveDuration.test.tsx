import type { ActiveTime } from "@calin/client/gen/ActiveTime";
import { createSignal, flush } from "solid-js";
import { afterEach, beforeEach, describe, expect, it, vi } from "vite-plus/test";
import { mount } from "../test/render";
import { ACTIVE_TICK_MS, ActiveDuration, activeMs } from "./ActiveDuration";

const NOW = 1_800_000_000_000;
const shown = (host: HTMLElement) => host.querySelector<HTMLElement>('[data-part="active-time"]');

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval", "Date"] });
  vi.setSystemTime(NOW);
});
afterEach(() => vi.useRealTimers());

describe("activeMs", () => {
  it("is the closed total while paused, and adds the open interval while it runs", () => {
    expect(activeMs({ spent_ms: 5_000, running_since: null }, NOW)).toBe(5_000);
    expect(activeMs({ spent_ms: 5_000, running_since: NOW - 60_000 }, NOW)).toBe(65_000);
  });

  it("never counts an open interval below zero when the clocks disagree", () => {
    expect(activeMs({ spent_ms: 5_000, running_since: NOW + 3_000 }, NOW)).toBe(5_000);
  });
});

describe("ActiveDuration", () => {
  it("shows the duration alone, named Active time, with no clock while paused", () => {
    const host = mount(() => <ActiveDuration time={{ spent_ms: 125_000, running_since: null }} />);
    const element = shown(host)!;
    expect(element.textContent).toBe("2 min 5 s");
    expect(element.getAttribute("title")).toBe("Active time");
    expect(element.getAttribute("aria-label")).toBe("Active time: 2 min 5 s");
    expect(vi.getTimerCount()).toBe(0);
  });

  it("shows zero", () => {
    const host = mount(() => <ActiveDuration time={{ spent_ms: 0, running_since: null }} />);
    expect(shown(host)?.textContent).toBe("0 s");
  });

  it("shows nothing when the server sends no active time", () => {
    const host = mount(() => <ActiveDuration time={undefined} />);
    expect(shown(host)).toBeNull();
  });

  it("ticks while an interval is open", () => {
    const host = mount(() => (
      <ActiveDuration time={{ spent_ms: 5_000, running_since: NOW - 60_000 }} />
    ));
    expect(shown(host)?.textContent).toBe("1 min 5 s");
    vi.advanceTimersByTime(60_000);
    flush();
    expect(shown(host)?.textContent).toBe("2 min 5 s");
  });

  it("freezes on the server's total when the interval closes, and stops its clock", () => {
    const [time, setTime] = createSignal<ActiveTime>({
      spent_ms: 5_000,
      running_since: NOW - 60_000,
    });
    const host = mount(() => <ActiveDuration time={time()} />);
    vi.advanceTimersByTime(ACTIVE_TICK_MS);
    setTime({ spent_ms: 70_000, running_since: null });
    flush();
    expect(shown(host)?.textContent).toBe("1 min 10 s");
    expect(vi.getTimerCount()).toBe(0);
    vi.advanceTimersByTime(60_000);
    flush();
    expect(shown(host)?.textContent).toBe("1 min 10 s");
  });

  it("follows each new total from the server, and resumes from it", () => {
    const [time, setTime] = createSignal<ActiveTime | undefined>(undefined);
    const host = mount(() => <ActiveDuration time={time()} />);
    setTime({ spent_ms: 30_000, running_since: null });
    flush();
    expect(shown(host)?.textContent).toBe("30 s");
    setTime({ spent_ms: 30_000, running_since: NOW });
    flush();
    vi.advanceTimersByTime(30_000);
    flush();
    expect(shown(host)?.textContent).toBe("1 min");
    setTime(undefined);
    flush();
    expect(shown(host)).toBeNull();
    expect(vi.getTimerCount()).toBe(0);
  });
});
