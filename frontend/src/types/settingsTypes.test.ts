import { describe, expect, it } from 'vitest';

import { isThemeMode, validateCheckInterval } from './settingsTypes';

describe('isThemeMode', () => {
  it('accepts supported themes and rejects everything else', () => {
    expect(isThemeMode('dark')).toBe(true);
    expect(isThemeMode('light')).toBe(true);
    expect(isThemeMode('solarized')).toBe(false);
    expect(isThemeMode(null)).toBe(false);
    expect(isThemeMode(42)).toBe(false);
  });
});

describe('validateCheckInterval', () => {
  it('accepts presets, custom durations in 15m-30d, and off when allowed', () => {
    expect(validateCheckInterval('15m', false)).toBeNull();
    expect(validateCheckInterval('90m', false)).toBeNull();
    expect(validateCheckInterval('6h', false)).toBeNull();
    expect(validateCheckInterval('2d', false)).toBeNull();
    expect(validateCheckInterval('30d', false)).toBeNull();
    expect(validateCheckInterval('off', true)).toBeNull();
  });

  it('rejects off when disallowed, out-of-range durations, and invalid syntax', () => {
    expect(validateCheckInterval('off', false)).not.toBeNull();
    expect(validateCheckInterval('5m', false)).not.toBeNull();
    expect(validateCheckInterval('31d', false)).not.toBeNull();
    expect(validateCheckInterval('0d', true)).not.toBeNull();
    expect(validateCheckInterval('', true)).not.toBeNull();
    expect(validateCheckInterval('hourly', true)).not.toBeNull();
  });
});
