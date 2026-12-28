import { describe, expect, it } from 'vitest';

import {
  validateAppName,
  validateDomain,
  validatePort,
  validateServerName,
} from './formValidators';

describe('form validators', () => {
  it('accepts valid names and domains', () => {
    expect(validateAppName('nginx')).toBeNull();
    expect(validateDomain('portal-1')).toBeNull();
    expect(validateServerName('mycloud')).toBeNull();
  });

  it('rejects invalid names and domains', () => {
    expect(validateAppName('Nginx')).not.toBeNull();
    expect(validateDomain('-portal')).not.toBeNull();
    expect(validateServerName('settings')).toBeNull();
  });

  it('validates port range', () => {
    expect(validatePort(1)).toBeNull();
    expect(validatePort(65535)).toBeNull();
    expect(validatePort(0)).not.toBeNull();
    expect(validatePort(65536)).not.toBeNull();
  });
});
