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

function show(
  healthMap: HealthMap | null,
  alerts: DashboardAlert[] | Error | Promise<never> = [alert],
) {
  vi.spyOn(vaultsApi, 'list').mockResolvedValue([]);
  vi.spyOn(auditApi, 'list').mockResolvedValue({ data: [], total: 0 } as never);
  vi.spyOn(healthApi, 'check').mockResolvedValue({ status: 'ok', uptimeSeconds: 1 } as never);
  vi.spyOn(statsApi, 'alerts').mockImplementation(async () => {
    if (alerts instanceof Error) throw alerts;
    return alerts;
  });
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
    // The totals look 30 days ahead, so they would claim more than the list shows
    expect(screen.getByTestId('status')).toHaveTextContent('1 needs attention');
  });

  it('counts a secret that is both expired and overdue once, as expired', async () => {
    vi.spyOn(statsApi, 'get').mockResolvedValue(stats);
    show(null, [{ ...alert, type: 'rotation_overdue' }, alert]);
    const panel = await attention();
    await panel.findByRole('link', { name: /OLD_KEY/ });
    expect(panel.getAllByRole('link')).toHaveLength(1);
    expect(panel.getByRole('link').querySelector('[data-state="expired"]')).not.toBeNull();
    expect(screen.getByTestId('status')).toHaveTextContent('1 needs attention');
  });

  it('adds what a shortened map left out, without repeating what it has', async () => {
    vi.spyOn(statsApi, 'get').mockResolvedValue(stats);
    show({ ...map, total: 6000 }, [alert, { ...alert, targetId: 's9', targetName: 'LATE_KEY' }]);
    const panel = await attention();
    expect(await panel.findByRole('link', { name: /LATE_KEY/ })).toBeInTheDocument();
    expect(panel.getAllByRole('link')).toHaveLength(2);
    expect(screen.getByTestId('status')).toHaveTextContent('2 need attention');
  });

  it('ranks what a shortened map left out together with what it has', async () => {
    vi.spyOn(statsApi, 'get').mockResolvedValue(stats);
    show({ ...map, total: 6000 }, [
      { ...alert, type: 'secret_expiring', targetId: 's9', targetName: 'A_LATER_KEY' },
    ]);
    const panel = await attention();
    await panel.findByRole('link', { name: /A_LATER_KEY/ });
    const names = panel.getAllByRole('link').map((link) => link.textContent);
    expect(names[0]).toContain('OLD_KEY');
    expect(names[1]).toContain('A_LATER_KEY');
  });

  it('gives a lower bound when it cannot see everything', async () => {
    vi.spyOn(statsApi, 'get').mockResolvedValue(stats);
    show(
      null,
      Array.from({ length: 50 }, (_, i) => ({ ...alert, targetId: `k${i}` })),
    );
    await waitFor(() =>
      expect(screen.getByTestId('status')).toHaveTextContent('At least 50 need attention'),
    );
  });

  it('gives a lower bound when there are more people than the API sends', async () => {
    vi.spyOn(statsApi, 'get').mockResolvedValue(stats);
    const people = Array.from({ length: 50 }, (_, i) => ({
      ...alert,
      type: 'member_inactive' as const,
      targetId: `u${i}`,
    }));
    show(map, people);
    await waitFor(() =>
      expect(screen.getByTestId('status')).toHaveTextContent('At least 51 need attention'),
    );
  });

  it('does not give an all-clear while half the answer is still loading', async () => {
    vi.spyOn(statsApi, 'get').mockResolvedValue(stats);
    show({ total: 1, secrets: [map.secrets[1]] } as HealthMap, new Promise<never>(() => {}));
    await screen.findByRole('heading', { name: 'Secret Health' });
    expect(screen.getByTestId('status')).toHaveTextContent('Checking for attention');
    expect(screen.queryByText(/Nothing is expired/)).not.toBeInTheDocument();
  });

  it('gives a lower bound when the alerts did not load', async () => {
    vi.spyOn(statsApi, 'get').mockResolvedValue(stats);
    show(map, new Error('Down'));
    await waitFor(() =>
      expect(screen.getByTestId('status')).toHaveTextContent('At least 1 needs attention'),
    );
    expect((await attention()).getByText('at least 1')).toBeInTheDocument();
  });

  it('says there are no alerts, not that nothing is due, with half the answer', async () => {
    vi.spyOn(statsApi, 'get').mockResolvedValue(stats);
    show({ total: 6000, secrets: [map.secrets[1]] } as HealthMap, []);
    expect(await (await attention()).findByText(/^No alerts\./)).toBeInTheDocument();
    expect(screen.getByTestId('status')).toHaveTextContent('No alerts');
    expect(screen.queryByText(/Nothing is expired/)).not.toBeInTheDocument();
  });

  it('does not claim that all is well when a shortened map is all it has', async () => {
    vi.spyOn(statsApi, 'get').mockResolvedValue(stats);
    show({ total: 6000, secrets: [map.secrets[1]] } as HealthMap, new Error('Down'));
    await attention();
    await waitFor(() =>
      expect(screen.getByTestId('status')).toHaveTextContent('Attention unknown'),
    );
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
