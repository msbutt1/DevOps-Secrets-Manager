import { QueryClient } from '@tanstack/react-query';
import { onAuthChange } from '@/lib/api-client';

export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      // Vaults, secrets and memberships change under other people's hands (a new vault role, a
      // rotated secret), so cached data is shown immediately but always revalidated when a page
      // mounts or the window regains focus.
      staleTime: 0,
      retry: 1,
      refetchOnWindowFocus: true,
    },
  },
});

// The next person to sign in on this tab must not see the last one's vaults
onAuthChange((authenticated) => {
  if (!authenticated) queryClient.clear();
});
