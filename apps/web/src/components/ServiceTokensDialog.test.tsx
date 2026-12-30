import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { serviceTokensApi } from '@/lib/api-client';
import type { ServiceToken } from '@/types/api';
import { ServiceTokensDialog } from './ServiceTokensDialog';

afterEach(() => vi.restoreAllMocks());

it('requires inline confirmation before revoking a service token', async () => {
  const token = {
    id: 't1',
    name: 'deploy',
    prefix: 'fake',
    createdAt: '2026-01-01',
  } as ServiceToken;
  const list = vi.spyOn(serviceTokensApi, 'list').mockResolvedValue([token]);
  const revoke = vi.spyOn(serviceTokensApi, 'revoke').mockImplementation(async () => {
    list.mockResolvedValue([]);
  });

  render(
    <QueryClientProvider client={new QueryClient()}>
      <ServiceTokensDialog
        isOpen
        vaultName="Payments"
        environmentId="e1"
        environmentName="prod"
        onClose={vi.fn()}
      />
    </QueryClientProvider>,
  );
  fireEvent.click(await screen.findByRole('button', { name: 'Revoke deploy' }));
  expect(screen.getByText('Revoke deploy? Jobs using it will fail.')).toBeInTheDocument();
  expect(revoke).not.toHaveBeenCalled();

  fireEvent.click(screen.getByRole('button', { name: 'Keep' }));
  expect(screen.queryByText('Revoke deploy? Jobs using it will fail.')).not.toBeInTheDocument();
  expect(revoke).not.toHaveBeenCalled();

  fireEvent.click(screen.getByRole('button', { name: 'Revoke deploy' }));
  fireEvent.click(screen.getByRole('button', { name: 'Revoke' }));
  await waitFor(() => expect(revoke).toHaveBeenCalledExactlyOnceWith('t1'));
  expect(await screen.findByText('No active tokens for this environment')).toBeInTheDocument();
});
