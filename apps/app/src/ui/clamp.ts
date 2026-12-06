/** `value` held between `min` and `max`. */
export const clampSize = (value: number, min: number, max: number): number =>
  Math.min(max, Math.max(min, value));
