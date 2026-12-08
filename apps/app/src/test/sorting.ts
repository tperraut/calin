import { expect } from "vite-plus/test";
import { find, settle } from "./render";

const header = (host: HTMLElement, name: string): HTMLElement => {
  const found = [...host.querySelectorAll<HTMLElement>('[role="columnheader"]')].find((one) =>
    (one.textContent ?? "").trim().startsWith(name),
  );
  if (found === undefined) throw new Error(`no column header ${name}`);
  return found;
};

/** A click on the header of a column, as a user sorts a table. */
export async function clickHeader(host: HTMLElement, name: string): Promise<void> {
  find(header(host, name), "button").click();
  await settle();
}

/**
 * Three clicks on one header: the rows go to `ascending`, then to `descending` (with the arrow
 * and `aria-sort` following), then back to the order they had before the first click.
 */
export async function expectSortCycle(
  host: HTMLElement,
  name: string,
  order: () => readonly string[],
  ascending: readonly string[],
  descending: readonly string[],
): Promise<void> {
  const original = [...order()];
  expect(original).not.toEqual(ascending);
  expect(original).not.toEqual(descending);
  expect(header(host, name).getAttribute("aria-sort")).toBe("none");
  expect(header(host, name).textContent).not.toMatch(/[↑↓]/);
  await clickHeader(host, name);
  expect(order()).toEqual(ascending);
  expect(header(host, name).getAttribute("aria-sort")).toBe("ascending");
  expect(header(host, name).textContent).toContain("↑");
  await clickHeader(host, name);
  expect(order()).toEqual(descending);
  expect(header(host, name).getAttribute("aria-sort")).toBe("descending");
  expect(header(host, name).textContent).toContain("↓");
  await clickHeader(host, name);
  expect(order()).toEqual(original);
  expect(header(host, name).getAttribute("aria-sort")).toBe("none");
  expect(header(host, name).textContent).not.toMatch(/[↑↓]/);
}

/** On a phone: picks a column in "Sort by". */
export async function chooseSortBy(host: HTMLElement, column: string): Promise<void> {
  const select = find<HTMLSelectElement>(host, 'select[aria-label="Sort by"]');
  const option = [...select.options].find((one) => one.textContent?.trim() === column);
  if (option === undefined) throw new Error(`no Sort by choice ${column}`);
  select.value = option.value;
  select.dispatchEvent(new Event("change", { bubbles: true }));
  await settle();
}

/** On a phone: the direction button next to "Sort by". */
export async function flipDirection(host: HTMLElement): Promise<void> {
  find(host, 'button[aria-label^="Direction"]').click();
  await settle();
}
