import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query';
import type { QueryClient } from '@tanstack/react-query';
import { secretsApi } from '@/lib/api-client';
import type { Secret, SecretCreateRequest, SecretUpdateRequest } from '@/types/api';
import { dashboardKeys } from './use-dashboard';
import { environmentKeys } from './use-environments';

export const secretKeys = {
  all: ['secrets'] as const,
  list: (envId: string) => [...secretKeys.all, 'list', envId] as const,
  detail: (id: string) => [...secretKeys.all, 'detail', id] as const,
  versions: (id: string) => [...secretKeys.all, 'versions', id] as const,
};

/** Call after any change to secrets: the lists, the counts on the tabs and the health map */
export function refreshSecrets(queryClient: QueryClient) {
  queryClient.invalidateQueries({ queryKey: secretKeys.all });
  queryClient.invalidateQueries({ queryKey: environmentKeys.all });
  queryClient.invalidateQueries({ queryKey: dashboardKeys.all });
}

export function useSecrets(envId: string) {
  return useQuery({
    queryKey: secretKeys.list(envId),
    queryFn: () => secretsApi.list(envId),
    enabled: !!envId,
  });
}

export function useCreateSecret() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ envId, data }: { envId: string; data: SecretCreateRequest }) =>
      secretsApi.create(envId, data),
    onSuccess: () => refreshSecrets(queryClient),
  });
}

export function useUpdateSecret() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id, data }: { id: string; data: SecretUpdateRequest }) =>
      secretsApi.update(id, data),
    onSuccess: () => refreshSecrets(queryClient),
  });
}

export function useDeleteSecret() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => secretsApi.delete(id),
    onSuccess: () => refreshSecrets(queryClient),
  });
}

export function useSecretVersions(secretId: string | undefined) {
  return useQuery({
    queryKey: secretKeys.versions(secretId ?? ''),
    queryFn: () => secretsApi.versions(secretId!),
    enabled: !!secretId,
  });
}

export function useRestoreSecretVersion() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id, version }: { id: string; version: number }) =>
      secretsApi.restoreVersion(id, version),
    onSuccess: () => refreshSecrets(queryClient),
  });
}
