import { QueryClient } from '@tanstack/react-query';
import { ApiRequestError, isAuditOutcomeError, onAuthChange } from '@/lib/api-client';
import { clearRecentVaults } from '@/lib/recent-vaults';

const teamQueryRoots = new Set([
  'access',
  'audit',
  'dashboard',
  'environments',
  'search',
  'secrets',
  'service-tokens',
  'vaults',
]);

export function dropTeamQueries(client: QueryClient) {
  // Some caches are cross-team, and environment and secret keys do not identify their team.
  // Removing queries also cancels their pending results. Keep membership discovery and account data.
  client.removeQueries({
    predicate: ({ queryKey }) =>
      (teamQueryRoots.has(String(queryKey[0])) &&
        !(queryKey[0] === 'dashboard' && queryKey[1] === 'health')) ||
      (queryKey[0] === 'orgs' && queryKey[1] !== 'list'),
  });
  clearRecentVaults();
}

export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      // Vaults, secrets and memberships change under other people's hands (a new vault role, a
      // rotated secret), so cached data is shown immediately but always revalidated when a page
      // mounts or the window regains focus.
      staleTime: 0,
      retry: (count, error) =>
        count < 1 &&
        !isAuditOutcomeError(error) &&
        !(error instanceof ApiRequestError && error.code === 'org_mfa_required'),
      refetchOnWindowFocus: true,
    },
  },
});

// The next person to sign in on this tab must not see the last one's vaults
onAuthChange((authenticated) => {
  if (!authenticated) queryClient.clear();
});
