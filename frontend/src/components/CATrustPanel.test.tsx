import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { CATrustPanel } from './CATrustPanel';

describe('CATrustPanel', () => {
  afterEach(() => {
    cleanup();
  });

  it('exposes the public root CA download link and switches platform guides', () => {
    const onOpenStandalone = vi.fn();
    render(() => <CATrustPanel onOpenStandalone={onOpenStandalone} />);

    const link = screen.getByRole('link', { name: 'Download Root CA Certificate' });
    expect(link.getAttribute('href')).toBe('/api/core/ca.crt');
    expect(link.getAttribute('download')).toBe('homestead-local-ca.crt');

    expect(screen.getByText(/Profile Downloaded/)).toBeTruthy();

    fireEvent.click(screen.getByRole('tab', { name: 'Linux' }));
    expect(screen.getByText(/update-ca-certificates/)).toBeTruthy();

    fireEvent.click(screen.getByRole('tab', { name: 'Windows' }));
    expect(screen.getByText(/Trusted Root Certification Authorities/)).toBeTruthy();

    fireEvent.click(screen.getByRole('link', { name: 'Open standalone setup page (/ca)' }));
    expect(onOpenStandalone).toHaveBeenCalledTimes(1);
  });

  it('hides the standalone link when already rendered standalone', () => {
    render(() => <CATrustPanel standalone />);
    expect(screen.getByRole('heading', { name: 'Trust Homestead on This Device' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'Open standalone setup page (/ca)' })).toBeNull();
  });
});
