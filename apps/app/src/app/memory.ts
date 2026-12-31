import type { Api } from "@calin/client/api/http";
import type { SystemMemory } from "@calin/client/gen/SystemMemory";
import { sizeParts, sizeWords } from "@calin/client/sizes";
import { createSignal } from "solid-js";
import type { IconName } from "../ui/icons";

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

/** Two sizes of one resource, the second its total, and the percentage of it in use. */
type Space = { bytes: number; total: number; percent: number };

/** The machine's memory in use and all it has; `undefined` where the server could not read it. */
export function memorySpace(use: SystemMemory): Space | undefined {
  return spaceOf(use.machine_used_bytes, use.machine_total_bytes, (used, total) => used / total);
}

/** The space left on Calin's disk and its size; `undefined` where the server could not read it. */
export function diskSpace(use: SystemMemory): Space | undefined {
  return spaceOf(use.disk_free_bytes, use.disk_total_bytes, (free, total) => 1 - free / total);
}

// An older server leaves fields out, which its type cannot say.
function spaceOf(
  bytes: number | null | undefined,
  total: number | null | undefined,
  share: (bytes: number, total: number) => number,
): Space | undefined {
  if (bytes == null || total == null || total === 0) return undefined;
  return { bytes, total, percent: Math.round(share(bytes, total) * 100) };
}

/** `23%`; `undefined` where the server could not read it. */
export function cpuText(use: SystemMemory): string | undefined {
  const percent = use.cpu_percent ?? undefined;
  return percent === undefined ? undefined : `${percent}%`;
}

/** `10.0 GB / 46.8 GB (21%)`; `short` drops a unit that repeats: `10.0 / 46.8 GB (21%)`. */
export function spaceText(space: Space, short: boolean): string {
  const bytes = sizeParts(space.bytes, true);
  const total = sizeParts(space.total, true);
  const first = short && bytes.unit === total.unit ? bytes.value : `${bytes.value} ${bytes.unit}`;
  return `${first} / ${total.value} ${total.unit} (${space.percent}%)`;
}

const size = (bytes: number) => sizeWords(bytes, true);

/** One resource of the machine, as the tooltip and Doctor list it. */
export type Reading = {
  icon: IconName;
  title: string;
  /** The share in use, from 0 to 100; `undefined` where it is not known. */
  percent: number | undefined;
  summary: string | undefined;
  details: { label: string; value: string; part?: boolean }[];
};

/** The memory Calin uses, then its server's and its processes' parts where both are known. */
function memoryDetails(use: SystemMemory): Reading["details"] {
  const { children_bytes: children, children_count: count } = use;
  const total = { label: "Used by Calin", value: size(use.server_bytes + (children ?? 0)) };
  if (children === null || count === null) return [total];
  const processes = `${count} ${count === 1 ? "process" : "processes"}`;
  return [
    total,
    { label: "Server", value: size(use.server_bytes), part: true },
    { label: `Agents, terminals, git (${processes})`, value: size(children), part: true },
  ];
}

/** The disk space Calin uses, then its parts; nothing before the server's first measure. */
function diskDetails(use: SystemMemory): Reading["details"] {
  const calin = use.calin_disk ?? undefined;
  if (calin === undefined) return [];
  const { worktrees_bytes: worktrees, tasks_bytes: tasks, database_bytes: database } = calin;
  return [
    { label: "Used by Calin (estimate)", value: size(worktrees + tasks + database) },
    { label: "Worktrees", value: size(worktrees), part: true },
    { label: "Task files, temporary ones included", value: size(tasks), part: true },
    { label: "Database", value: size(database), part: true },
  ];
}

/** Every number the server could read, by resource. */
export function readingsOf(use: SystemMemory): Reading[] {
  const cpu = use.cpu_percent ?? undefined;
  const memory = memorySpace(use);
  const disk = diskSpace(use);
  const readings: Reading[] = [];
  if (cpu !== undefined) {
    readings.push({
      icon: "cpu",
      title: "Processor",
      percent: cpu,
      summary: "All cores together",
      details: [],
    });
  }
  readings.push({
    icon: "memory",
    title: "Memory",
    percent: memory?.percent,
    summary: memory && `${size(memory.bytes)} used of ${size(memory.total)}`,
    details: memoryDetails(use),
  });
  if (disk !== undefined) {
    readings.push({
      icon: "disk",
      title: "Disk",
      percent: disk.percent,
      summary: `${size(disk.bytes)} free of ${size(disk.total)}`,
      details: diskDetails(use),
    });
  }
  return readings;
}

/** The readings as sentences, for a screen reader. */
export function readingsText(readings: Reading[]): string {
  return readings
    .map(({ title, percent, summary, details }) => {
      const facts = [
        percent === undefined ? undefined : `${percent}% in use`,
        summary,
        ...details.map(({ label, value }) => `${label}: ${value}`),
      ];
      return `${title}: ${facts.filter((fact) => fact !== undefined).join(", ")}.`;
    })
    .join(" ");
}
