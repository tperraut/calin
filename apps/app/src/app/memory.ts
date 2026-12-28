import type { Api } from "@calin/client/api/http";
import type { SystemMemory } from "@calin/client/gen/SystemMemory";
import { sizeParts, sizeWords } from "@calin/client/sizes";
import { createSignal } from "solid-js";

/** How often the use is read while the tab is visible. */
export const MEMORY_REFRESH_MS = 10_000;

export type MemoryStore = ReturnType<typeof createMemory>;

/** The memory Calin uses and the use of its machine, for the status bar and Doctor. */
export function createMemory(api: Pick<Api, "getSystemMemory">) {
  const [use, setUse] = createSignal<SystemMemory | undefined>();
  let reading: Promise<void> | undefined;
  const refresh = (): Promise<void> => {
    // A failed read keeps the last value: the status bar is a summary, not where errors show.
    reading ??= api
      .getSystemMemory()
      .then(setUse, () => undefined)
      .then(() => {
        reading = undefined;
      });
    return reading;
  };
  return {
    /** `undefined` until the first read. */
    use,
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

/** The server and everything it started. */
const calinBytes = (use: SystemMemory) => use.server_bytes + (use.children_bytes ?? 0);

/** The whole machine's memory; `undefined` where the server could not read it. */
function machineOf(use: SystemMemory) {
  // An older server leaves the machine's fields out.
  const used = use.machine_used_bytes ?? undefined;
  const total = use.machine_total_bytes ?? undefined;
  if (used === undefined || total === undefined || total === 0) return undefined;
  return { used, total, percent: `${Math.round((used / total) * 100)}%` };
}

/** The share of the machine's memory in use, `21%`; `undefined` where it is not known. */
export function memoryPercent(use: SystemMemory): string | undefined {
  return machineOf(use)?.percent;
}

/** `23%`; `undefined` where the server could not read it. */
export function cpuText(use: SystemMemory): string | undefined {
  const percent = use.cpu_percent ?? undefined;
  return percent === undefined ? undefined : `${percent}%`;
}

/**
 * Calin's memory, the machine's memory in use and all it has, then the share in use:
 * `6.7 GB / 10.0 GB / 46.8 GB (21%)`. `short` writes a unit they share once:
 * `6.7 / 10.0 / 46.8 GB (21%)`. Calin's alone where the machine's is not known.
 */
export function memoryText(use: SystemMemory, short: boolean): string {
  const machine = machineOf(use);
  if (machine === undefined) return sizeWords(calinBytes(use), true);
  const sizes = [calinBytes(use), machine.used, machine.total].map((bytes) =>
    sizeParts(bytes, true),
  );
  const unitOnce = short && sizes.every((size) => size.unit === sizes[0].unit);
  const text = sizes
    .map((size, at) =>
      unitOnce && at < sizes.length - 1 ? size.value : `${size.value} ${size.unit}`,
    )
    .join(" / ");
  return `${text} (${machine.percent})`;
}

/** Every number in full words, for the tooltip and Doctor. */
export function memoryTip(use: SystemMemory): string {
  const { children_bytes: bytes, children_count: count } = use;
  const cpu = cpuText(use);
  const machine = machineOf(use);
  const lines = [
    cpu === undefined ? undefined : `Processor of this machine, all cores together: ${cpu} in use.`,
    `Memory used by Calin and everything it started: ${sizeWords(calinBytes(use), true)}.`,
    bytes === null || count === null
      ? undefined
      : `Of it, the server: ${sizeWords(use.server_bytes, true)}; agents, terminals and git: ${sizeWords(bytes, true)}, ${count} ${count === 1 ? "process" : "processes"}.`,
    machine === undefined
      ? undefined
      : `Memory in use on this machine, by Calin and everything else: ${sizeWords(machine.used, true)} of ${sizeWords(machine.total, true)} (${machine.percent}).`,
  ];
  return lines.filter((line) => line !== undefined).join(" ");
}
