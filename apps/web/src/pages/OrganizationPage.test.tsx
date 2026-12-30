import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import type { ReactNode } from 'react';
import { orgsApi } from '@/lib/api-client';
import { OrganizationPage } from './OrganizationPage';

vi.mock('@/components/AppLayout', () => ({
  AppLayout: ({ children }: { children: ReactNode }) => <main>{children}</main>,
}));
vi.mock('@/contexts/AuthContext', () => ({
  useAuth: () => ({ user: { id: 'owner1' } }),
}));
vi.mock('@/contexts/OrganizationContext', () => ({
  useCurrentOrganization: () => ({
    currentOrganization: { id: 'org1', role: 'owner', name: 'Payments', vaultCount: 0 },
  }),
}));

afterEach(() => vi.restoreAllMocks());

it('keeps an invitation until its revocation is confirmed inline', async () => {
  vi.spyOn(orgsApi, 'list').mockResolvedValue([]);
  vi.spyOn(orgsApi, 'listMembers').mockResolvedValue([]);
  const list = vi
    .spyOn(orgsApi, 'listInvites')
    .mockResolvedValue([
      { id: 'i1', email: 'new@example.com', role: 'viewer', expiresAt: '2026-01-01' } as Awaited<
        ReturnType<typeof orgsApi.listInvites>
      >[number],
    ]);
  const revoke = vi.spyOn(orgsApi, 'revokeInvite').mockImplementation(async () => {
    list.mockResolvedValue([]);
  });
  render(
    <QueryClientProvider client={new QueryClient()}>
      <OrganizationPage />
    </QueryClientProvider>,
  );
  const trigger = () =>
    screen.getByRole('button', { name: 'Revoke invitation for new@example.com' });
  fireEvent.click(
    await screen.findByRole('button', { name: 'Revoke invitation for new@example.com' }),
  );
  expect(
    screen.getByText('Revoke the invitation for new@example.com? Their link will stop working.'),
  ).toBeInTheDocument();
  expect(revoke).not.toHaveBeenCalled();

  fireEvent.click(screen.getByRole('button', { name: 'Keep' }));
  expect(revoke).not.toHaveBeenCalled();
  fireEvent.click(trigger());
  fireEvent.click(screen.getByRole('button', { name: 'Revoke' }));
  await waitFor(() => expect(revoke).toHaveBeenCalledExactlyOnceWith('org1', 'i1'));
  expect(await screen.findByText('No pending invitations')).toBeInTheDocument();
});
