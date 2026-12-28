/**
 * Extracts a human-readable message from an unknown thrown value.
 * @param error - Value caught in a catch block.
 * @param fallback - Message returned when the error has no message string.
 * @returns Display-safe error message.
 */
export function getErrorMessage(error: unknown, fallback: string): string {
  return error instanceof Error && error.message ? error.message : fallback;
}
