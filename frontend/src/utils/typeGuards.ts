/**
 * Narrows an unknown value to a non-null, non-array object.
 * @param value - Value to inspect.
 * @returns Whether `value` can be treated as a record.
 */
export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}
