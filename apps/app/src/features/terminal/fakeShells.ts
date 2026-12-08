// What the terminal tests replace the sockets and xterm with; the tests play the server's side.
import type { TerminalHandlers, TerminalRequest } from "@calin/client/api/terminal";

/** One record per shell opened. */
export const opened: { request: TerminalRequest; handlers: TerminalHandlers; closed: boolean }[] =
  [];

/** The terminal opener: remembers each shell and what was done to it. */
export const fakeOpener = () => (request: TerminalRequest, handlers: TerminalHandlers) => {
  const shell = { request, handlers, closed: false };
  opened.push(shell);
  return {
    write: () => undefined,
    resize: () => undefined,
    close: () => {
      shell.closed = true;
    },
  };
};

/** xterm measures glyphs to lay out, which happy-dom cannot. */
export const fakeView = () => ({
  write: () => undefined,
  fit: () => ({ cols: 100, rows: 30 }),
  focus: () => undefined,
  dispose: () => undefined,
});
