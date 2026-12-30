import { fireEvent, render, screen } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import type { ReactNode } from 'react';
import { vaultsApi } from '@/lib/api-client';
import type { Vault } from '@/types/api';
import { VaultsListPage } from './VaultsListPage';

vi.mock('@/components/AppLayout', () => ({
  AppLayout: ({ title, children }: { title: string; children: ReactNode }) => (
    <main>
      <h1>{title}</h1>
      {children}
    </main>
  ),
}));
vi.mock('@/contexts/OrganizationContext', () => ({
  useCurrentOrganization: () => ({ currentOrganization: { id: 'org1', role: 'owner' } }),
}));

afterEach(() => vi.restoreAllMocks());

it('shows a distinct search empty state and clears the search', async () => {
  vi.spyOn(vaultsApi, 'list').mockResolvedValue([
    { id: 'v1', name: 'Payments', userRole: 'owner' } as Vault,
  ]);
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter>
        <VaultsListPage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  await screen.findByRole('link', { name: 'Payments' });
  expect(screen.getByRole('heading', { level: 1, name: 'Vaults' })).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Edit Payments' })).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Delete Payments' })).toBeInTheDocument();

  const search = screen.getByRole('textbox', { name: 'Search vaults' });
  fireEvent.change(search, { target: { value: 'orders' } });
  expect(screen.getByText('No vault matches orders.')).toBeInTheDocument();
  expect(screen.queryByText('No vaults you can access')).not.toBeInTheDocument();
  fireEvent.click(screen.getByRole('button', { name: 'Clear search' }));
  expect(search).toHaveValue('');
  expect(screen.getByRole('link', { name: 'Payments' })).toBeInTheDocument();
});
