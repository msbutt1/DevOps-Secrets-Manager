import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import type { ReactNode } from 'react';
import { auditApi, vaultsApi } from '@/lib/api-client';
import type { AuditEvent, AuditFilters, Vault } from '@/types/api';
import { AuditPage } from './AuditPage';

vi.mock('@/components/AppLayout', () => ({
  AppLayout: ({ children, actions }: { children: ReactNode; actions: ReactNode }) => (
    <main>
      {actions}
      {children}
    </main>
  ),
}));
vi.mock('@/contexts/OrganizationContext', () => ({
  useCurrentOrganization: () => ({ currentOrganization: { id: 'org1' } }),
}));

const timestamp = '2026-06-10T12:00:00Z';
const events: AuditEvent[] = Array.from({ length: 120 }, (_, i) => ({
  id: String(i + 1),
  timestamp,
  action: 'secret.created',
  targetName: 'KEY_' + (i + 1),
  targetType: 'secret',
  targetId: null,
  userId: 'user1',
  userEmail: 'owner@example.com',
  organizationId: 'org1',
  serviceTokenId: null,
  vaultId: 'v1',
  vaultName: 'Payments',
  environmentId: null,
  environmentName: null,
  ipAddress: null,
  userAgent: null,
  metadata: { source: 'test' },
}));

const getPage = ({ page = 1, limit = 25 }: AuditFilters = {}) => ({
  page,
  limit,
  total: events.length,
  data: events.slice((page - 1) * limit, page * limit),
  hasMore: page * limit < events.length,
});

function show(desktop = true) {
  const matchMedia = window.matchMedia;
  vi.spyOn(window, 'matchMedia').mockImplementation((query) => ({
    ...matchMedia(query),
    matches: desktop,
  }));
  return render(
    <QueryClientProvider client={new QueryClient()}>
      <AuditPage />
    </QueryClientProvider>,
  );
}

const eventButton = (key: string) =>
  screen.findByRole('button', {
    name: new RegExp('secret\\.created, ' + key + ', '),
  });

beforeEach(() => {
  vi.spyOn(vaultsApi, 'list').mockResolvedValue([{ id: 'v1', name: 'Payments' } as Vault]);
  vi.spyOn(auditApi, 'list').mockImplementation(async (filters) => getPage(filters));
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

it('moves keyboard focus by row, selects with the target button, and clears on page and filter changes', async () => {
  show();
  const first = await eventButton('KEY_1');
  const second = await eventButton('KEY_2');
  expect(first).toHaveAccessibleName(/secret\.created, KEY_1, Jun 10, 2026/);
  first.focus();
  fireEvent.keyDown(first, { key: 'ArrowDown' });
  expect(second).toHaveFocus();
  fireEvent.keyDown(second, { key: 'ArrowUp' });
  expect(first).toHaveFocus();
  fireEvent.click(first);
  expect(first).toHaveAttribute('aria-pressed', 'true');
  expect(screen.getByRole('heading', { name: 'Event Details' })).toBeInTheDocument();
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

  fireEvent.click(screen.getByRole('button', { name: 'Next page' }));
  const nextPage = await eventButton('KEY_26');
  expect(nextPage).toHaveAttribute('aria-pressed', 'false');
  fireEvent.click(nextPage.closest('tr')!);
  expect(nextPage).toHaveAttribute('aria-pressed', 'true');
  fireEvent.change(screen.getByLabelText('User:'), { target: { value: 'owner@example.com' } });
  expect(await eventButton('KEY_1')).toHaveAttribute('aria-pressed', 'false');
  expect(screen.getByText('Page 1 of 5')).toBeInTheDocument();
  expect(screen.getByText('Select an event to view details.')).toBeInTheDocument();
});

it('opens event details in a named dialog on narrow screens and restores focus', async () => {
  show(false);
  const target = await eventButton('KEY_1');
  fireEvent.click(target);
  const dialog = screen.getByRole('dialog', { name: 'Event Details' });
  expect(within(dialog).getByRole('region', { name: 'Event metadata' })).toBeInTheDocument();
  expect(target).toHaveAttribute('aria-pressed', 'true');
  fireEvent.keyDown(dialog, { key: 'Escape' });
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  expect(target).toHaveFocus();
});

function trackDownload() {
  const create = vi.fn((_file: Blob) => 'blob:test');
  vi.stubGlobal(
    'URL',
    class extends URL {
      static createObjectURL = create;
      static revokeObjectURL = vi.fn();
    },
  );
  const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
  return { create, click };
}

it('exports all filtered events in sequential batches and reports progress', async () => {
  const download = trackDownload();
  const list = vi.mocked(auditApi.list);
  let finishSecondPage: (result: ReturnType<typeof getPage>) => void = () => {};
  const secondPage = new Promise<ReturnType<typeof getPage>>((resolve) => {
    finishSecondPage = resolve;
  });
  list.mockImplementation(async (filters) =>
    filters?.limit === 50 && filters.page === 2 ? secondPage : getPage(filters),
  );
  show();
  await eventButton('KEY_1');
  fireEvent.change(screen.getByLabelText('Vault:'), { target: { value: 'v1' } });
  fireEvent.change(screen.getByLabelText('Action:'), { target: { value: 'secret.created' } });
  fireEvent.change(screen.getByLabelText('User:'), { target: { value: 'owner@example.com' } });
  fireEvent.change(screen.getByLabelText('From:'), { target: { value: '2026-06-01' } });
  fireEvent.change(screen.getByLabelText('To:'), { target: { value: '2026-06-10' } });
  await eventButton('KEY_1');
  const activeFilters = list.mock.lastCall?.[0];
  list.mockClear();
  fireEvent.click(screen.getByRole('button', { name: 'Export CSV' }));
  expect(await screen.findByRole('button', { name: 'Exporting 50 of 120...' })).toBeDisabled();
  expect(list.mock.calls).toEqual([1, 2].map((page) => [{ ...activeFilters, page, limit: 50 }]));
  expect(download.click).not.toHaveBeenCalled();

  await act(async () => finishSecondPage(getPage({ page: 2, limit: 50 })));
  expect(list.mock.lastCall).toEqual([{ ...activeFilters, page: 3, limit: 50 }]);
  expect(download.click).toHaveBeenCalledTimes(1);
  const blob = download.create.mock.calls[0][0];
  const csv = await new Promise<string>((resolve) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result));
    reader.readAsText(blob);
  });
  expect(csv.split('\n')).toHaveLength(121);
  expect(csv).toContain('"KEY_120"');
});

it('stops an export at the moment it was asked for, even when the filter ends today', async () => {
  trackDownload();
  const list = vi.mocked(auditApi.list);
  show();
  await eventButton('KEY_1');
  const today = new Date();
  const day = [today.getFullYear(), today.getMonth() + 1, today.getDate()]
    .map((n) => String(n).padStart(2, '0'))
    .join('-');
  fireEvent.change(screen.getByLabelText('To:'), { target: { value: day } });
  await eventButton('KEY_1');
  list.mockClear();
  fireEvent.click(screen.getByRole('button', { name: 'Export CSV' }));
  await waitFor(() => expect(list).toHaveBeenCalledTimes(3));
  const ends = list.mock.calls.map(([filters]) => filters?.endDate ?? '');
  expect(new Set(ends).size).toBe(1);
  expect(Date.parse(ends[0])).toBeLessThanOrEqual(Date.now());
});

it('reports a failed batch and does not download a partial CSV', async () => {
  const download = trackDownload();
  vi.mocked(auditApi.list).mockImplementation(async (filters) => {
    if (filters?.limit === 50 && filters.page === 2) throw new Error('Offline');
    return getPage(filters);
  });
  show();
  await eventButton('KEY_1');
  fireEvent.click(screen.getByRole('button', { name: 'Export CSV' }));
  await waitFor(() =>
    expect(screen.getByRole('alert')).toHaveTextContent('Could not export the audit log.'),
  );
  expect(download.create).not.toHaveBeenCalled();
  expect(download.click).not.toHaveBeenCalled();
  expect(screen.getByRole('button', { name: 'Export CSV' })).toBeEnabled();
});
