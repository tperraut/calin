const MB = 1024 * 1024;

/** "12 B", "3 KB", "1.5 MB": a size as a person reads it. Pure. */
export function sizeWords(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < MB) return `${Math.ceil(bytes / 1024)} KB`;
  return `${(bytes / MB).toFixed(1)} MB`;
}
