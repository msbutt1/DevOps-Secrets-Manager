import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { Link, MemoryRouter, Route, Routes } from 'react-router-dom';
import { Home } from 'lucide-react';
import { AppLayout } from '@/components/AppLayout';
import { AuthProvider, useAuth } from '@/contexts/AuthContext';
import { OrganizationProvider } from '@/contexts/OrganizationContext';
import { clearTokens, setTokens } from '@/lib/api-client';
import { rememberVault } from '@/lib/recent-vaults';
import { DashboardPage } from '@/pages/DashboardPage';
import { ProtectedRoute, TeamRoute, VaultTeamRoute } from './ProtectedRoute';

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
const orgA = {
  id: 'open',
  name: 'Operations',
  role: 'admin',
  require_mfa: false,
  mfa_blocked: false,
  vault_count: 1,
};
const orgB = {
  id: 'restricted',
  name: 'Payments',
  role: 'owner',
  require_mfa: true,
  mfa_blocked: true,
};

const TeamContent = () => (
  <AppLayout title="Team" icon={Home}>
    <p>Team content</p>
  </AppLayout>
);

const Settings = () => {
  const { refreshUser } = useAuth();
  return (
    <>
      <button onClick={() => void refreshUser()}>Refresh account</button>
      <Link to="/team">Back to team</Link>
      <Link to="/vaults/v1">Back to vault</Link>
    </>
  );
};

const show = (path: string, includeBlocked = true, selected = orgB.id) => {
  let enrolled = false;
  let requireMfa = includeBlocked;
  window.localStorage.setItem('dsm.currentOrganization.u1', selected);
  setTokens({ accessToken: 'access', expiresIn: 900 });
  const fetchMock = vi.fn(async (url: string) => {
    if (url === '/api/auth/me') return json({ id: 'u1', mfa_enabled: enrolled });
    if (url === '/api/orgs') {
      return json([
        orgA,
        { ...orgB, require_mfa: requireMfa, mfa_blocked: requireMfa && !enrolled },
      ]);
    }
    if (url === '/api/vaults/v1') {
      if (requireMfa && !enrolled) {
        return json(
          {
            error: 'org_mfa_required',
            message: 'Payments requires two-factor login.',
            organization: { id: orgB.id, name: orgB.name },
          },
          403,
        );
      }
      return json({ id: 'v1', organization_id: orgB.id, organization_name: orgB.name });
    }
    return json({ message: 'Unexpected request', error: 'unexpected' }, 500);
  });
  vi.stubGlobal('fetch', fetchMock);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <AuthProvider>
        <OrganizationProvider>
          <MemoryRouter initialEntries={[path]}>
            <Routes>
              <Route
                path="/"
                element={
                  <ProtectedRoute>
                    <DashboardPage />
                  </ProtectedRoute>
                }
              />
              <Route
                path="/team"
                element={
                  <ProtectedRoute>
                    <TeamRoute title="Team" icon={Home}>
                      <TeamContent />
                    </TeamRoute>
                  </ProtectedRoute>
                }
              />
              <Route
                path="/vaults"
                element={
                  <TeamRoute title="Vaults" icon={Home}>
                    <TeamContent />
                  </TeamRoute>
                }
              />
              <Route
                path="/vaults/:id"
                element={
                  <ProtectedRoute>
                    <VaultTeamRoute title="Vault">
                      <TeamContent />
                    </VaultTeamRoute>
                  </ProtectedRoute>
                }
              />
              <Route
                path="/settings"
                element={
                  <ProtectedRoute>
                    <Settings />
                  </ProtectedRoute>
                }
              />
            </Routes>
          </MemoryRouter>
        </OrganizationProvider>
      </AuthProvider>
    </QueryClientProvider>,
  );
  return {
    client,
    fetchMock,
    enroll: () => {
      enrolled = true;
    },
    requireMfa: () => {
      requireMfa = true;
    },
  };
};

const blockedHeading = () =>
  screen.findByRole('heading', { name: 'Payments requires two-factor login' });

afterEach(() => {
  act(() => clearTokens());
  window.localStorage.clear();
  vi.unstubAllGlobals();
});

it('blocks a dashboard before it requests scoped data, with Settings and Logout available', async () => {
  const { fetchMock } = show('/');
  expect(await blockedHeading()).toHaveFocus();
  expect(screen.getByRole('button', { name: 'Logout' })).toBeInTheDocument();
  expect(fetchMock.mock.calls.map(([url]) => url).sort()).toEqual(['/api/auth/me', '/api/orgs']);
  fireEvent.click(screen.getByRole('link', { name: 'Set Up Two-Factor Login' }));
  expect(screen.getByRole('button', { name: 'Refresh account' })).toBeVisible();
});

it('keeps the switcher focused when selecting a blocked team and reopens after account enrollment', async () => {
  const { enroll } = show('/team');
  await blockedHeading();
  const switcher = () => screen.getByRole('combobox', { name: 'Organization:' });
  fireEvent.change(switcher(), { target: { value: orgA.id } });
  expect(await screen.findByText('Team content')).toBeVisible();
  switcher().focus();
  fireEvent.change(switcher(), { target: { value: orgB.id } });
  expect(await blockedHeading()).toBeVisible();
  expect(switcher()).toHaveFocus();
  fireEvent.click(screen.getByRole('link', { name: 'Set Up Two-Factor Login' }));
  enroll();
  fireEvent.click(screen.getByRole('button', { name: 'Refresh account' }));
  fireEvent.click(screen.getByRole('link', { name: 'Back to team' }));
  expect(await screen.findByText('Team content')).toBeVisible();
});

it('uses the directly linked vault team on a refusal even when another team is selected', async () => {
  show('/vaults/v1', true, orgA.id);
  expect(await blockedHeading()).toHaveFocus();
  const switcher = screen.getByRole('combobox', { name: 'Organization:' });
  expect(switcher).toHaveValue(orgA.id);
  expect(screen.queryByText('Team content')).not.toBeInTheDocument();
  fireEvent.change(switcher, { target: { value: orgB.id } });
  expect(await screen.findByRole('heading', { name: 'Vaults' })).toBeVisible();
});

it('rechecks a blocked vault link after account enrollment', async () => {
  const { enroll } = show('/vaults/v1', true, orgA.id);
  await blockedHeading();
  fireEvent.click(screen.getByRole('link', { name: 'Set Up Two-Factor Login' }));
  enroll();
  fireEvent.click(screen.getByRole('button', { name: 'Refresh account' }));
  fireEvent.click(screen.getByRole('link', { name: 'Back to vault' }));
  expect(await screen.findByText('Team content')).toBeVisible();
  expect(screen.getByRole('combobox', { name: 'Organization:' })).toHaveValue(orgA.id);
});

it('removes cached metadata and cancels pending team queries when discovery reports an access loss', async () => {
  const { client, requireMfa } = show('/team', false);
  expect(await screen.findByText('Team content')).toBeVisible();
  const vaultKey = ['vaults', 'detail', 'v1'];
  const secretKey = ['secrets', 'list', 'e1'];
  client.setQueryData(vaultKey, { name: 'Production payments' });
  client.setQueryData(['sessions'], [{ id: 'session' }]);
  act(() => rememberVault({ id: 'v1', name: 'Production payments' }));
  let finish!: (data: unknown) => void;
  const pending = client
    .fetchQuery({
      queryKey: secretKey,
      queryFn: () =>
        new Promise((resolve) => {
          finish = resolve;
        }),
    })
    .catch((error) => error);
  requireMfa();
  await act(() => client.invalidateQueries({ queryKey: ['orgs', 'list'] }));
  expect(await blockedHeading()).toHaveFocus();
  expect(screen.queryByText('Production payments')).not.toBeInTheDocument();
  finish(['PAYMENT_KEY']);
  expect(await pending).toMatchObject({ name: 'Error', message: 'CancelledError' });
  expect(client.getQueryState(secretKey)).toBeUndefined();
  expect(client.getQueryState(vaultKey)).toBeUndefined();
  expect(client.getQueryData(['sessions'])).toEqual([{ id: 'session' }]);
  await waitFor(() => expect(screen.queryByText('Team content')).not.toBeInTheDocument());
});
