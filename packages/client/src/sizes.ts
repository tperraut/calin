const KB = 1024;
const MB = KB * KB;
const GB = MB * KB;

/** A size split into its number and its unit: `{ value: "1.5", unit: "MB" }`. Pure. */
export function sizeParts(bytes: number): { value: string; unit: "B" | "KB" | "MB" | "GB" } {
  if (bytes < KB) return { value: `${bytes}`, unit: "B" };
  if (bytes < MB) return { value: `${Math.ceil(bytes / KB)}`, unit: "KB" };
  if (bytes < GB) return { value: (bytes / MB).toFixed(1), unit: "MB" };
  return { value: (bytes / GB).toFixed(1), unit: "GB" };
}

/** "12 B", "3 KB", "1.5 MB", "1.2 GB": a size as a person reads it. Pure. */
export function sizeWords(bytes: number): string {
  const { value, unit } = sizeParts(bytes);
  return `${value} ${unit}`;
}
