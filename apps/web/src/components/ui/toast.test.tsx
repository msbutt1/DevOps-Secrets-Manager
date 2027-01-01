import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Toast, ToastClose, ToastProvider, ToastViewport } from './toast';

describe('ToastClose', () => {
  it('has a name, since it shows only an icon', () => {
    render(
      <ToastProvider>
        <Toast open>
          <ToastClose />
        </Toast>
        <ToastViewport />
      </ToastProvider>,
    );
    expect(screen.getByRole('button', { name: 'Close notification' })).toBeInTheDocument();
  });
});
