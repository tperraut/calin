// Numbers in words, shared by both apps.

/** "1.0" → "1", "1.5" → "1.5". */
export function trimZero(value: string): string {
  return value.endsWith(".0") ? value.slice(0, -2) : value;
}

/** "1 repo", "3 repos": the count with the word that goes with it. */
export const counted = (count: number, one: string, many: string): string =>
  `${count} ${count === 1 ? one : many}`;

/** 850 → "0.9 s", 12_400 → "12 s", 95_000 → "1 min 35 s", 3_720_000 → "1 h 2 min". */
export function formatDuration(ms: number): string {
  const total = Math.max(0, ms);
  // Rounded in tenths first: toFixed alone reads 0.85 (0.8499… as a float) as 0.8.
  if (total < 10_000) return `${trimZero((Math.round(total / 100) / 10).toFixed(1))} s`;
  const seconds = Math.round(total / 1000);
  if (seconds < 60) return `${seconds} s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60)
    return seconds % 60 === 0 ? `${minutes} min` : `${minutes} min ${seconds % 60} s`;
  const hours = Math.floor(minutes / 60);
  return minutes % 60 === 0 ? `${hours} h` : `${hours} h ${minutes % 60} min`;
}
