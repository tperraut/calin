import { render, type JSX } from "@solidjs/web";
import { flush } from "solid-js";

const mounted: Array<() => void> = [];

/** Renders into the document, as the app does; the setup file unmounts after each test. */
export function mount(ui: () => JSX.Element): HTMLElement {
  const host = document.createElement("div");
  document.body.append(host);
  const dispose = render(ui, host);
  mounted.push(() => {
    dispose();
    host.remove();
  });
  flush();
  return host;
}

export function unmountAll(): void {
  for (const unmount of mounted.splice(0)) unmount();
}

/** The one element matching `selector` under `root`; fails the test when there is none. */
export function find<T extends Element = HTMLElement>(root: ParentNode, selector: string): T {
  const element = root.querySelector<T>(selector);
  if (!element) throw new Error(`nothing matches ${selector}`);
  return element;
}

/** Lets promise callbacks that are already resolved run, then applies what they changed. */
export async function settle(): Promise<void> {
  for (let turn = 0; turn < 5; turn += 1) await Promise.resolve();
  flush();
}
