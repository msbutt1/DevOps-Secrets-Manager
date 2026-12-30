import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import type { ReactNode } from 'react';
import { auditApi, healthApi, statsApi, vaultsApi } from '@/lib/api-client';
import type { DashboardAlert, DashboardStats, HealthMap } from '@/types/api';
import { DashboardPage } from './DashboardPage';

vi.mock('@/components/AppLayout', () => ({
  AppLayout: ({ children, status }: { children: ReactNode; status?: ReactNode[] }) => (
    <main>
      <div data-testid="status">{status}</div>
      {children}
    </main>
  ),
}));
vi.mock('@/contexts/OrganizationContext', () => ({
  useCurrentOrganization: () => ({ currentOrganization: { id: 'o1', role: 'owner' } }),
}));

const stats = {
  secrets: 9,
  vaults: 1,
  environments: 2,
  users: 3,
  activeUsers: 2,
  activeWindowDays: 30,
  secretsExpired: 1,
  secretsExpiringSoon: 4,
  secretsRotationOverdue: 0,
  expiringSoonDays: 30,
} as DashboardStats;

const alert = {
  type: 'secret_expired',
  severity: 'high',
  message: 'OLD_KEY has expired',
  vaultId: 'v1',
  vaultName: 'payments',
  environmentName: 'production',
  targetId: 's1',
  targetName: 'OLD_KEY',
  dueAt: '2020-01-01T12:00:00Z',
} as DashboardAlert;

const map = {
  total: 2,
  secrets: [
    {
      secretId: 's1',
      keyName: 'OLD_KEY',
      vaultId: 'v1',
      vaultName: 'payments',
      environmentId: 'e1',
      environmentName: 'production',
      state: 'expired',
      expiresAt: '2020-01-01T12:00:00Z',
      rotationDueAt: null,
    },
    {
      secretId: 's2',
      keyName: 'FINE_KEY',
      vaultId: 'v1',
      vaultName: 'payments',
      environmentId: 'e1',
      environmentName: 'production',
      state: 'none',
      expiresAt: null,
      rotationDueAt: null,
    },
  ],
} as HealthMap;

function show(healthMap: HealthMap | null) {
  vi.spyOn(vaultsApi, 'list').mockResolvedValue([]);
  vi.spyOn(auditApi, 'list').mockResolvedValue({ data: [], total: 0 } as never);
  vi.spyOn(healthApi, 'check').mockResolvedValue({ status: 'ok', uptimeSeconds: 1 } as never);
  vi.spyOn(statsApi, 'alerts').mockResolvedValue([alert]);
  vi.spyOn(statsApi, 'healthMap').mockResolvedValue(healthMap);
  render(
    <QueryClientProvider
      client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}
    >
      <MemoryRouter>
        <DashboardPage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

const attention = async () => {
  const heading = await screen.findByRole('heading', { name: 'Needs attention' });
  return within(heading.closest('.win-panel') as HTMLElement);
};

describe('DashboardPage', () => {
  afterEach(() => vi.restoreAllMocks());

  it('counts attention the way the map does and links to the exact secret', async () => {
    vi.spyOn(statsApi, 'get').mockResolvedValue(stats);
    show(map);
    const link = await (await attention()).findByRole('link', { name: /OLD_KEY/ });
    expect(link).toHaveAttribute('href', '/vaults/v1?env=production&q=OLD_KEY');
    await waitFor(() =>
      expect(screen.getByTestId('status')).toHaveTextContent('1 needs attention'),
    );
    expect((await attention()).getAllByRole('link')).toHaveLength(1);
  });

  it('falls back to the alerts when the API has no map', async () => {
    vi.spyOn(statsApi, 'get').mockResolvedValue(stats);
    show(null);
    expect(await (await attention()).findByRole('link', { name: /OLD_KEY/ })).toHaveAttribute(
      'href',
      '/vaults/v1?env=production&q=OLD_KEY',
    );
    expect(screen.getByTestId('status')).toHaveTextContent('5 need attention');
  });

  it('asks for the totals again when they failed', async () => {
    const get = vi
      .spyOn(statsApi, 'get')
      .mockRejectedValueOnce(new Error('Down'))
      .mockResolvedValue(stats);
    show(map);
    fireEvent.click(await screen.findByRole('button', { name: 'Try Again' }));
    expect(await screen.findByRole('heading', { name: 'Needs attention' })).toBeInTheDocument();
    expect(get).toHaveBeenCalledTimes(2);
  });
});
