import { fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { describe, expect, it, vi } from 'vitest';

import { RecoveryCodeModal } from './RecoveryCodeModal';

describe('RecoveryCodeModal', () => {
  it('requires saved confirmation before continuing and surfaces clipboard errors', async () => {
    const onConfirm = vi.fn();
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText: vi.fn().mockRejectedValueOnce(new Error('denied')) },
    });

    render(() => (
      <RecoveryCodeModal
        code="ABCD-EFGH-JKLM-NPQR"
        confirmLabel="Continue"
        showInvalidatedNotice
        onConfirm={onConfirm}
      />
    ));

    const confirmBtn = screen.getByRole('button', { name: 'Continue' });
    expect(confirmBtn.hasAttribute('disabled')).toBe(true);

    fireEvent.keyDown(window, { key: 'Escape' });
    expect(onConfirm).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: 'Copy' }));
    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('Copy failed');
    });

    fireEvent.click(screen.getByRole('checkbox', { name: /I have saved this recovery code/ }));
    expect(confirmBtn.hasAttribute('disabled')).toBe(false);
    fireEvent.click(confirmBtn);
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });
});
