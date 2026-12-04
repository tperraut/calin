// The one module that touches xterm.js; it is loaded with the first terminal, and once.
import { FitAddon } from "@xterm/addon-fit";
import { WebLinksAddon } from "@xterm/addon-web-links";
import { Terminal, type ITheme } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";

export type TerminalSize = { cols: number; rows: number };

export type TerminalView = {
  /** Output of the shell. */
  write(data: Uint8Array | string): void;
  /** Sizes the grid to its element; `undefined` while the element is not laid out. */
  fit(): TerminalSize | undefined;
  focus(): void;
  dispose(): void;
};

export type TerminalViewOptions = {
  /** Keys typed and text pasted. */
  onInput: (data: string) => void;
  /** Reports that are raw bytes rather than text (some mouse modes). */
  onBytes: (bytes: Uint8Array<ArrayBuffer>) => void;
};

// xterm paints with concrete colours, so they are read from the tokens (tokens.css).
function theme(): ITheme {
  const style = getComputedStyle(document.documentElement);
  const token = (name: string): string => style.getPropertyValue(name).trim();
  const ansi = {
    black: token("--c-panel"),
    red: token("--c-state-error"),
    green: token("--c-state-done"),
    yellow: token("--c-code-string"),
    blue: token("--c-accent"),
    magenta: token("--c-code-number"),
    cyan: token("--c-code-type"),
    white: token("--c-code-default"),
  };
  return {
    background: token("--c-panel"),
    foreground: token("--c-code-default"),
    cursor: token("--c-code-default"),
    cursorAccent: token("--c-panel"),
    selectionBackground: token("--c-selected"),
    ...ansi,
    brightBlack: token("--c-muted"),
    brightRed: ansi.red,
    brightGreen: ansi.green,
    brightYellow: ansi.yellow,
    brightBlue: token("--c-accent-hover"),
    brightMagenta: ansi.magenta,
    brightCyan: ansi.cyan,
    brightWhite: token("--c-text"),
  };
}

const isGrid = (size: Partial<TerminalSize> | undefined): boolean =>
  Number.isFinite(size?.cols) && Number.isFinite(size?.rows);

export function createTerminalView(
  parent: HTMLElement,
  options: TerminalViewOptions,
): TerminalView {
  const style = getComputedStyle(document.documentElement);
  const terminal = new Terminal({
    fontFamily: style.getPropertyValue("--font-mono").trim(),
    fontSize: Number.parseInt(style.getPropertyValue("--t-mono"), 10) || 13,
    cursorBlink: true,
    scrollback: 5000,
    theme: theme(),
  });
  const fit = new FitAddon();
  terminal.loadAddon(fit);
  terminal.loadAddon(new WebLinksAddon());
  terminal.open(parent);
  const subscriptions = [
    terminal.onData((data) => options.onInput(data)),
    // A "binary string": one character per byte.
    terminal.onBinary((data) => options.onBytes(Uint8Array.from(data, (c) => c.charCodeAt(0)))),
  ];
  return {
    write: (data) => terminal.write(data),
    fit() {
      if (!isGrid(fit.proposeDimensions())) return undefined;
      fit.fit();
      return { cols: terminal.cols, rows: terminal.rows };
    },
    focus: () => terminal.focus(),
    dispose() {
      for (const subscription of subscriptions) subscription.dispose();
      terminal.dispose();
    },
  };
}
