import { describe, expect, it, vi } from "vite-plus/test";
import { find, mount, settle } from "../test/render";
import { Select } from "./Select";

describe("Select", () => {
  it("draws its own arrow inside the padding and gives the value picked", async () => {
    const onChange = vi.fn();
    const host = mount(() => (
      <Select label="Branch" onChange={onChange}>
        <option value="dev">dev</option>
        <option value="main">main</option>
      </Select>
    ));
    const select = find<HTMLSelectElement>(host, 'select[aria-label="Branch"]');
    expect(select.classList.contains("appearance-none")).toBe(true);
    expect(host.querySelector('[data-icon="unfolded"]')).not.toBeNull();
    select.value = "main";
    select.dispatchEvent(new Event("change", { bubbles: true }));
    await settle();
    expect(onChange).toHaveBeenCalledExactlyOnceWith("main");
  });
});
