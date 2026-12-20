import {
  createTerminalOpener,
  type TerminalClient,
  type TerminalEnd,
} from "@calin/client/api/terminal";
import { createEffect, createSignal, Show } from "solid-js";
import { Button } from "../../ui/Button";
import type { TerminalView } from "./xterm";

/** Sent to a shell that starts before its element could be measured. */
const DEFAULT_SIZE = { cols: 80, rows: 24 };

/** What the user reads once a shell is over. */
export function endWords(end: TerminalEnd): string {
  switch (end.kind) {
    case "exit":
      return end.code === null || end.code === 0
        ? "The shell ended."
        : `The shell ended with code ${end.code}.`;
    case "error":
      return `The shell could not start: ${end.message}`;
    case "lost":
      return end.opened ? "The connection to the shell was lost." : "Could not reach the shell.";
  }
}

const openTerminal = createTerminalOpener();

/**
 * One shell in one worktree (the home repo, when it has no task), in its own socket. It says "Starting a shell…" at once, until the
 * shell answers. It stays alive while hidden, and fits its grid again when shown.
 */
export function Shell(props: { task?: string; sessionRepoId?: string; visible: boolean }) {
  const [state, setState] = createSignal<"starting" | "open" | { ended: string }>("starting");
  const [round, setRound] = createSignal(0);
  let host: HTMLDivElement | undefined;
  let view: TerminalView | undefined;
  let client: TerminalClient | undefined;

  const refit = () => {
    const size = view?.fit();
    if (size !== undefined) client?.resize(size.cols, size.rows);
  };

  const start = (task: string | undefined, sessionRepoId: string | undefined) => {
    setState("starting");
    let stopped = false;
    let observer: ResizeObserver | undefined;
    void import("./xterm").then(({ createTerminalView }) => {
      if (stopped || host === undefined) return;
      host.replaceChildren();
      view = createTerminalView(host, {
        onInput: (data) => client?.write(data),
        onBytes: (bytes) => client?.write(bytes),
      });
      const size = view.fit() ?? DEFAULT_SIZE;
      client = openTerminal(
        { sessionId: task, sessionRepoId, cols: size.cols, rows: size.rows },
        {
          onOpen: () => setState("open"),
          onData: (bytes) => view?.write(bytes),
          onEnd: (end) => setState({ ended: endWords(end) }),
        },
      );
      observer = new ResizeObserver(refit);
      observer.observe(host);
      view.focus();
    });
    return () => {
      stopped = true;
      observer?.disconnect();
      client?.close();
      view?.dispose();
      client = undefined;
      view = undefined;
    };
  };

  createEffect(
    () => [props.task, props.sessionRepoId, round()] as const,
    ([task, sessionRepoId]) => start(task, sessionRepoId),
  );
  createEffect(
    () => props.visible,
    (visible) => {
      if (!visible) return;
      refit();
      view?.focus();
    },
  );

  const ended = () => {
    const now = state();
    return typeof now === "object" ? now.ended : undefined;
  };
  return (
    <div class={["relative min-h-0 flex-1 flex-col", props.visible ? "flex" : "hidden"]}>
      <Show when={state() === "starting"}>
        <p class="m-0 px-4 py-2 text-muted">Starting a shell…</p>
      </Show>
      <Show when={ended()}>
        {(text) => (
          <div class="flex flex-wrap items-center gap-2 px-4 py-2">
            <span class="text-muted">{text()}</span>
            <Button size="small" onClick={() => setRound((n) => n + 1)}>
              Start again
            </Button>
          </div>
        )}
      </Show>
      <div
        role="group"
        aria-label="Terminal"
        class="min-h-60 flex-1 overflow-hidden rounded-box border border-line bg-panel p-2"
      >
        <div ref={(element) => (host = element)} class="h-full" />
      </div>
    </div>
  );
}
