// The schedule chooser's model: what the user picks, as one cron expression and back.

/** Mon…Sun as the chooser lists them, with the cron value of each (Sunday is 0). */
export const WEEK = [
  { name: "Mon", value: 1 },
  { name: "Tue", value: 2 },
  { name: "Wed", value: 3 },
  { name: "Thu", value: 4 },
  { name: "Fri", value: 5 },
  { name: "Sat", value: 6 },
  { name: "Sun", value: 0 },
] as const;

export type Schedule =
  | { kind: "daily" | "weekdays"; hour: number; minute: number }
  | { kind: "weekly"; hour: number; minute: number; days: readonly number[] }
  | { kind: "hours"; every: number; minute: number }
  | { kind: "custom"; cron: string };

export type ScheduleKind = Schedule["kind"];

export const KINDS: readonly { value: ScheduleKind; label: string }[] = [
  { value: "daily", label: "Every day" },
  { value: "weekdays", label: "Weekdays" },
  { value: "weekly", label: "Weekly" },
  { value: "hours", label: "Every N hours" },
  { value: "custom", label: "Custom" },
];

export const EVERY_DAY_AT_TWO: Schedule = { kind: "daily", hour: 2, minute: 0 };

const WEEKDAYS = "1-5";

/** The cron expression of a choice. */
export function cronOf(schedule: Schedule): string {
  switch (schedule.kind) {
    case "daily":
      return `${schedule.minute} ${schedule.hour} * * *`;
    case "weekdays":
      return `${schedule.minute} ${schedule.hour} * * ${WEEKDAYS}`;
    case "weekly":
      return `${schedule.minute} ${schedule.hour} * * ${[...schedule.days].sort((a, b) => a - b).join(",")}`;
    case "hours":
      return `${schedule.minute} */${schedule.every} * * *`;
    case "custom":
      return schedule.cron.trim().split(/\s+/).join(" ");
  }
}

/** A number as cron writes it, without a leading zero, between `from` and `to`. */
function numberIn(text: string | undefined, from: number, to: number): number | undefined {
  if (text === undefined || !/^(0|[1-9]\d*)$/.test(text)) return undefined;
  const value = Number(text);
  return value >= from && value <= to ? value : undefined;
}

/** The days of a day-of-week list ("1,3,5", "1-3", "0,7"), Sunday as 0; none when it is not one. */
function daysOf(text: string): readonly number[] | undefined {
  const days = new Set<number>();
  for (const item of text.split(",")) {
    const [from, to, ...rest] = item.split("-");
    const first = numberIn(from, 0, 7);
    const last = to === undefined ? first : numberIn(to, 0, 7);
    if (rest.length > 0 || first === undefined || last === undefined || first > last) {
      return undefined;
    }
    for (let day = first; day <= last; day += 1) days.add(day % 7);
  }
  return [...days].sort((a, b) => a - b);
}

/** The choice that makes `cron`; Custom, holding the text, for anything else. */
export function choiceOf(cron: string): Schedule {
  const custom: Schedule = { kind: "custom", cron };
  const [minuteText, hourText, day, month, weekday, ...more] = cron.trim().split(/\s+/);
  const minute = numberIn(minuteText, 0, 59);
  if (minute === undefined || more.length > 0 || day !== "*" || month !== "*") return custom;
  const step = /^\*\/(\d+)$/.exec(hourText ?? "");
  const every = numberIn(step?.[1], 1, 23);
  if (every !== undefined && weekday === "*") return { kind: "hours", every, minute };
  const hour = numberIn(hourText, 0, 23);
  if (hour === undefined || weekday === undefined) return custom;
  if (weekday === "*") return { kind: "daily", hour, minute };
  if (weekday === WEEKDAYS) return { kind: "weekdays", hour, minute };
  const days = daysOf(weekday);
  return days === undefined ? custom : { kind: "weekly", hour, minute, days };
}

/** The same time of day in another kind; Custom keeps what the old choice said. */
export function switchedTo(kind: ScheduleKind, from: Schedule): Schedule {
  if (from.kind === kind) return from;
  const minute = from.kind === "custom" ? 0 : from.minute;
  const hour = from.kind === "custom" || from.kind === "hours" ? 2 : from.hour;
  switch (kind) {
    case "daily":
    case "weekdays":
      return { kind, hour, minute };
    case "weekly":
      return { kind, hour, minute, days: from.kind === "weekly" ? from.days : [1] };
    case "hours":
      return { kind, every: 6, minute };
    case "custom":
      return { kind, cron: cronOf(from) };
  }
}

/** The days with `day` switched; at least one stays. */
export function toggledDays(days: readonly number[], day: number): readonly number[] {
  if (!days.includes(day)) return [...days, day];
  return days.length === 1 ? days : days.filter((one) => one !== day);
}

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

/** How far ahead `at` is, in a few words: "in 15 min", "in 15 h", "in 2 d". */
export function inWords(at: number, now: number): string {
  const ahead = Math.max(0, at - now);
  if (ahead < MINUTE) return "in under a minute";
  if (ahead < HOUR) return `in ${Math.floor(ahead / MINUTE)} min`;
  if (ahead < DAY) return `in ${Math.floor(ahead / HOUR)} h`;
  return `in ${Math.floor(ahead / DAY)} d`;
}

/** A moment as a weekday and a time, in this browser's time zone: "Mon 08:00". */
export function weekdayAndTime(at: number): string {
  const date = new Date(at);
  const weekday = date.toLocaleDateString("en-GB", { weekday: "short" });
  const time = date.toLocaleTimeString("en-GB", {
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  });
  return `${weekday} ${time}`;
}
