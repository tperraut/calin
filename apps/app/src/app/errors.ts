/** What an error says, for the line under the control that failed. */
export const messageOf = (error: unknown): string =>
  error instanceof Error ? error.message : String(error);
