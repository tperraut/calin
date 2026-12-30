import { afterEach, beforeEach, expect, it, vi } from "vite-plus/test";
import { SHORTCUTS, keyAction, type KeyAction } from "../../app/keys";
import { createTerminalView, type TerminalView } from "./xterm";

const typed: string[] = [];
const actions: KeyAction[] = [];
let host: HTMLElement;
let view: TerminalView;
// As the shell's own listener (app/Shell.tsx), on the document.
const app = (event: KeyboardEvent) => {
  const action = keyAction(event, { view: "inbox" }, SHORTCUTS);
  if (action !== undefined) actions.push(action);
};

beforeEach(() => {
  typed.length = actions.length = 0;
  // xterm measures its font on a canvas, which happy-dom has not.
  vi.stubGlobal(
    "OffscreenCanvas",
    class {
      getContext = () => ({
        measureText: () => ({ width: 8, fontBoundingBoxAscent: 10, fontBoundingBoxDescent: 3 }),
      });
    },
  );
  host = document.createElement("div");
  document.body.append(host);
  document.addEventListener("keydown", app);
  view = createTerminalView(host, {
    onInput: (data) => typed.push(data),
    onBytes: () => undefined,
  });
});

afterEach(() => {
  view.dispose();
  host.remove();
  document.removeEventListener("keydown", app);
  vi.unstubAllGlobals();
});

const pressJ = (modifier: "ctrlKey" | "metaKey") => {
  const event = new KeyboardEvent("keydown", {
    key: "j",
    code: "KeyJ",
    keyCode: 74,
    [modifier]: true,
    bubbles: true,
    cancelable: true,
  });
  host.querySelector("textarea")?.dispatchEvent(event);
};

it("sends Ctrl+J to the shell as a newline, and the app never sees it", () => {
  pressJ("ctrlKey");
  expect(typed).toEqual(["\n"]);
  expect(actions).toEqual([]);
});

it("lets ⌘J through to the app, and sends the shell nothing", () => {
  pressJ("metaKey");
  expect(typed).toEqual([]);
  expect(actions).toEqual([{ go: "/new" }]);
});
