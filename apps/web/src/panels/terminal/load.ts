import { TERMINAL_FONT, TERMINAL_FONT_SIZE, type TerminalModule } from "./types";

/**
 * The terminal's face, self-hosted and fetched on first use. xterm measures its cells once, when
 * it opens, so the face must be in before; without it (offline, failed) the fallback is measured.
 */
const loadTerminalFont = (): Promise<unknown> =>
  document.fonts?.load(`${TERMINAL_FONT_SIZE}px ${TERMINAL_FONT}`).catch(() => undefined) ??
  Promise.resolve();

/** xterm.js arrives with the first terminal, and once. */
export const loadTerminalModule = (): Promise<TerminalModule> =>
  Promise.all([import("./xterm"), loadTerminalFont()]).then(([module]) => module.default);
