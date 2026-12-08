import type { Api } from "@calin/client/api/http";
import type { SystemMemory } from "@calin/client/gen/SystemMemory";
import { sizeParts, sizeWords } from "@calin/client/sizes";
import { createSignal } from "solid-js";

/** How often the memory is read while the tab is visible. */
export const MEMORY_REFRESH_MS = 10_000;

/** What Chromium browsers add to `performance`; it is in no DOM typing. */
type ChromiumPerformance = Performance & {
  memory?: { usedJSHeapSize: number };
  measureUserAgentSpecificMemory?: () => Promise<{ bytes: number }>;
};

/**
 * What this page uses, in bytes, where the browser says: the whole page's measure when the page
 * is cross-origin isolated (Calin does not set that, so rarely), else the JavaScript heap of
 * Chromium browsers. Safari and Firefox say nothing: `undefined`. Never throws.
 */
export async function webMemoryBytes(
  perf: Performance = performance,
  isolated: boolean = globalThis.crossOriginIsolated === true,
): Promise<number | undefined> {
  try {
    const chromium = perf as ChromiumPerformance;
    if (isolated && typeof chromium.measureUserAgentSpecificMemory === "function") {
      try {
        return (await chromium.measureUserAgentSpecificMemory()).bytes;
      } catch {
        // Refused or unsupported at this moment: the heap is the next best number.
      }
    }
    const heap = chromium.memory?.usedJSHeapSize;
    return typeof heap === "number" ? heap : undefined;
  } catch {
    return undefined;
  }
}

export type MemoryStore = ReturnType<typeof createMemory>;

/** This page's memory and the server's, for the status bar and Doctor. */
export function createMemory(
  api: Pick<Api, "getSystemMemory">,
  readWeb: () => Promise<number | undefined> = webMemoryBytes,
) {
  const [web, setWeb] = createSignal<number | undefined>();
  const [server, setServer] = createSignal<SystemMemory | undefined>();
  // The whole-page measure can take seconds: a read still running is not started twice.
  let reading: Promise<void> | undefined;
  const refresh = (): Promise<void> => {
    // A failed read keeps the last value: the status bar is a summary, not where errors show.
    reading ??= Promise.all([
      readWeb().then(
        (bytes) => {
          if (bytes !== undefined) setWeb(bytes);
        },
        () => undefined,
      ),
      api.getSystemMemory().then(setServer, () => undefined),
    ]).then(() => {
      reading = undefined;
    });
    return reading;
  };
  return {
    /** Bytes the page uses; `undefined` where the browser does not say. */
    web,
    /** `undefined` until the first read. */
    server,
    refresh,
    /** Reads now, every ten seconds while the tab shows, and when it shows again. */
    start(): () => void {
      void refresh();
      const timer = setInterval(() => {
        if (!document.hidden) void refresh();
      }, MEMORY_REFRESH_MS);
      const onVisible = () => {
        if (!document.hidden) void refresh();
      };
      document.addEventListener("visibilitychange", onVisible);
      return () => {
        clearInterval(timer);
        document.removeEventListener("visibilitychange", onVisible);
      };
    },
  };
}

/**
 * `web 85.0 MB · server 142.0 MB`; `short` drops the labels and a unit both numbers share:
 * `85.0 · 142.0 MB`. Only what is known is written; `undefined` when nothing is.
 */
export function memoryText(
  web: number | undefined,
  server: SystemMemory | undefined,
  short: boolean,
): string | undefined {
  const parts = [
    web === undefined ? undefined : { label: "web", bytes: web },
    server === undefined ? undefined : { label: "server", bytes: server.server_bytes },
  ].filter((part) => part !== undefined);
  if (parts.length === 0) return undefined;
  if (!short)
    return parts.map((part) => `${part.label} ${sizeWords(part.bytes, true)}`).join(" · ");
  const sizes = parts.map((part) => sizeParts(part.bytes, true));
  const sameUnit = sizes.every((size) => size.unit === sizes[0].unit);
  return sizes
    .map((size, at) =>
      sameUnit && at < sizes.length - 1 ? size.value : `${size.value} ${size.unit}`,
    )
    .join(" · ");
}

/** Every number in full words, for the tooltip and Doctor; says when the browser has no number. */
export function memoryTip(web: number | undefined, server: SystemMemory | undefined): string {
  const lines = [
    web === undefined
      ? "This browser does not report the memory of a page."
      : `Memory used by this page (JavaScript heap, as the browser reports it): ${sizeWords(web, true)}.`,
  ];
  if (server !== undefined) {
    lines.push(
      `Memory used by the Calin server process (resident memory): ${sizeWords(server.server_bytes, true)}.`,
    );
    const { children_bytes: bytes, children_count: count } = server;
    if (bytes !== null && count !== null) {
      lines.push(
        `Processes Calin started (agents, terminals, git): ${sizeWords(bytes, true)}, ${count} ${count === 1 ? "process" : "processes"}.`,
      );
    }
  }
  return lines.join(" ");
}
