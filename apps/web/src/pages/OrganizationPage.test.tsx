import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import type { ReactNode } from 'react';
import { ApiRequestError, orgsApi } from '@/lib/api-client';
import { OrganizationProvider } from '@/contexts/OrganizationContext';
import type { Organization } from '@/types/api';
import { OrganizationPage } from './OrganizationPage';

vi.mock('@/components/AppLayout', () => ({
  AppLayout: ({ children, description }: { children: ReactNode; description?: ReactNode }) => (
    <main>
      {description}
      {children}
    </main>
  ),
}));
const auth = vi.hoisted(() => ({
  user: { id: 'owner1', mfaEnabled: false },
  isAuthenticated: true,
}));
vi.mock('@/contexts/AuthContext', () => ({
  useAuth: () => auth,
}));

const org: Organization = {
  id: 'org1',
  role: 'owner',
  name: 'Payments',
  vaultCount: 0,
  requireMfa: false,
  mfaBlocked: false,
};
const show = (organization: Organization = org) => {
  vi.spyOn(orgsApi, 'list').mockResolvedValue([organization]);
  vi.spyOn(orgsApi, 'listMembers').mockResolvedValue([]);
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter>
        <OrganizationProvider>
          <OrganizationPage />
        </OrganizationProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
};
beforeEach(() => {
  auth.user.mfaEnabled = false;
  vi.spyOn(orgsApi, 'listInvites').mockResolvedValue([]);
});
afterEach(() => vi.restoreAllMocks());

it('keeps an invitation until its revocation is confirmed inline', async () => {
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
  show();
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

const setting = () =>
  screen.findByRole('checkbox', { name: /Require two-factor login for everyone in Payments/ });

it('requires account enrollment before an owner can enable the team setting', async () => {
  show();
  const checkbox = await setting();
  expect(checkbox).toBeDisabled();
  expect(checkbox).toHaveAccessibleDescription(
    /Turn on two-factor login for your own account first/,
  );
  expect(screen.getByRole('link', { name: 'Go to Settings' })).toHaveAttribute('href', '/settings');
  expect(
    screen.getByText('Service tokens are not people. They keep working without it.'),
  ).toBeVisible();
});

it('lets an admin rename the team and only read the policy', async () => {
  show({ ...org, requireMfa: true, role: 'admin' });
  expect(await screen.findByText('Required')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Rename organization' })).toBeVisible();
  expect(screen.queryByRole('checkbox')).not.toBeInTheDocument();
});

it('confirms enabling, keeps the previous value on audit failure, and turns off directly', async () => {
  auth.user.mfaEnabled = true;
  const updated = { ...org, requireMfa: true };
  let finishSaving!: (org: Organization) => void;
  const update = vi
    .spyOn(orgsApi, 'update')
    .mockRejectedValueOnce(
      new ApiRequestError('The audit log could not record this.', 'audit_unavailable', 503),
    )
    .mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finishSaving = resolve;
        }),
    )
    .mockImplementationOnce(async () => {
      vi.mocked(orgsApi.list).mockResolvedValue([org]);
      return org;
    });
  show();
  const checkbox = await setting();
  fireEvent.click(checkbox);
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
  expect(checkbox).toHaveFocus();
  expect(update).not.toHaveBeenCalled();

  fireEvent.click(checkbox);
  fireEvent.click(screen.getByRole('button', { name: 'Require It' }));
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'The audit log could not record this.',
  );
  expect(checkbox).not.toBeChecked();
  expect(checkbox).toHaveFocus();

  fireEvent.click(checkbox);
  fireEvent.click(screen.getByRole('button', { name: 'Require It' }));
  expect(await screen.findByText('Saving...')).toBeVisible();
  expect(checkbox).toBeDisabled();
  expect(checkbox).not.toBeChecked();
  // jsdom keeps focus on a disabled control; a browser moves it to the body
  const elsewhere = screen.getByRole('button', { name: 'Rename organization' });
  elsewhere.focus();
  elsewhere.blur();
  vi.mocked(orgsApi.list).mockResolvedValue([updated]);
  finishSaving(updated);
  await waitFor(() => expect(checkbox).toBeChecked());
  await waitFor(() => expect(checkbox).toHaveFocus());
  expect(update).toHaveBeenNthCalledWith(2, 'org1', { requireMfa: true });

  fireEvent.click(checkbox);
  await waitFor(() => expect(checkbox).not.toBeChecked());
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  expect(update).toHaveBeenNthCalledWith(3, 'org1', { requireMfa: false });
});
