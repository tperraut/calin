import { createSignal, flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { find, mount } from "../test/render";
import { Switch } from "./Switch";

describe("Switch", () => {
  it("is a switch with the state in aria-checked, and reports the opposite on a click", () => {
    const onChange = vi.fn();
    const host = mount(() => <Switch label="Switch Nightly off" checked onChange={onChange} />);
    const toggle = find(host, "button");
    expect(toggle.getAttribute("role")).toBe("switch");
    expect(toggle.getAttribute("aria-checked")).toBe("true");
    expect(toggle.getAttribute("aria-label")).toBe("Switch Nightly off");
    toggle.click();
    expect(onChange).toHaveBeenCalledWith(false);
  });

  it("follows its value, and is 44 px high on a phone", () => {
    const [on, setOn] = createSignal(false);
    const host = mount(() => <Switch label="Switch Nightly on" checked={on()} onChange={setOn} />);
    const toggle = find(host, "button");
    expect(toggle.getAttribute("aria-checked")).toBe("false");
    expect(toggle.className).toContain("min-h-11");
    toggle.click();
    flush();
    expect(toggle.getAttribute("aria-checked")).toBe("true");
  });

  it("does nothing when disabled", () => {
    const onChange = vi.fn();
    const host = mount(() => (
      <Switch label="Switch" checked={false} disabled onChange={onChange} />
    ));
    find(host, "button").click();
    expect(onChange).not.toHaveBeenCalled();
  });
});
