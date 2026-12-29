import { useState, useCallback, useEffect, useRef } from 'react';
import { useParams, Link, useSearchParams } from 'react-router-dom';
import { AppLayout } from '@/components/AppLayout';
import { Panel, Button, Input } from '@/components/win95';
import { ConfirmDialog } from '@/components/ConfirmDialog';
import { SecretFormDialog } from '@/components/SecretFormDialog';
import { VaultFormDialog } from '@/components/VaultFormDialog';
import { EnvironmentFormDialog } from '@/components/EnvironmentFormDialog';
import { RevealSecretDialog } from '@/components/RevealSecretDialog';
import { ExpiryBadge } from '@/components/ExpiryBadge';
import { SecretHistoryDialog } from '@/components/SecretHistoryDialog';
import { ImportEnvDialog } from '@/components/ImportEnvDialog';
import { CopySecretsDialog } from '@/components/CopySecretsDialog';
import { formatDotenv } from '@/lib/dotenv';
import { downloadText } from '@/lib/download';
import { ApiRequestError, secretsApi } from '@/lib/api-client';
import { forgetVault, rememberVault } from '@/lib/recent-vaults';
import { rotationStatus } from '@/lib/rotation';
import { RotateKeyDialog } from '@/components/RotateKeyDialog';
import { ServiceTokensDialog } from '@/components/ServiceTokensDialog';
import { EmptyState } from '@/components/EmptyState';
import { RoleBadge } from '@/components/RoleBadge';
import { PermissionGate, usePermission } from '@/components/PermissionGate';
import { LoadingState } from '@/components/LoadingState';
import { ErrorMessage } from '@/components/ErrorMessage';
import { useVault, useUpdateVault } from '@/hooks/use-vaults';
import {
  useEnvironments,
  useCreateEnvironment,
  useDeleteEnvironment,
} from '@/hooks/use-environments';
import { useSecrets, useCreateSecret, useUpdateSecret, useDeleteSecret } from '@/hooks/use-secrets';
import {
  Eye,
  History,
  Upload,
  Download,
  EyeOff,
  Pencil,
  Trash2,
  AlertTriangle,
  ChevronLeft,
  Plus,
  Layers,
  Users,
  RefreshCw,
  Tag,
  Copy,
  Check,
  Loader2,
  KeyRound,
} from 'lucide-react';
import type { Secret, Environment, EnvironmentName } from '@/types/api';
import { ROLE_PERMISSIONS } from '@/types/api';
import { isProductionEnvironment } from '@/lib/environments';
import { useToast } from '@/hooks/use-toast';
import { useDocumentTitle } from '@/hooks/use-document-title';

const formatDate = (dateStr: string) => {
  const date = new Date(dateStr);
  return date.toLocaleDateString('en-US', {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
  });
};

const formatDateTime = (dateStr: string) => {
  const date = new Date(dateStr);
  return date.toLocaleString('en-US', {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  });
};

const VaultView = ({ id }: { id: string }) => {
  const [activeEnv, setActiveEnv] = useState<EnvironmentName>('');
  const [searchParams, setSearchParams] = useSearchParams();
  // A search result links here with the environment and key name it matched
  const [filter, setFilter] = useState(() => searchParams.get('q') ?? '');
  const [selectedSecrets, setSelectedSecrets] = useState<Set<string>>(new Set());

  // Dialog states
  const [revealSecret, setRevealSecret] = useState<Secret | null>(null);
  const [historySecret, setHistorySecret] = useState<Secret | null>(null);
  const [revealedValue, setRevealedValue] = useState<string | null>(null);
  const [revealing, setRevealing] = useState(false);
  // Counts opened, closed and requested reveals, so a late answer can be told apart
  const revealRequest = useRef(0);
  const [revealExpiresIn, setRevealExpiresIn] = useState<number | undefined>(undefined);
  const [deleteConfirm, setDeleteConfirm] = useState<string | null>(null);
  const [deleteEnvConfirm, setDeleteEnvConfirm] = useState(false);
  const [bulkDeleteConfirm, setBulkDeleteConfirm] = useState(false);
  const [editSecret, setEditSecret] = useState<Secret | null>(null);
  const [showCreateSecret, setShowCreateSecret] = useState(false);
  const [showCreateEnv, setShowCreateEnv] = useState(false);
  const [showEditVault, setShowEditVault] = useState(false);
  const [showRotateKey, setShowRotateKey] = useState(false);
  const [showTokens, setShowTokens] = useState(false);
  const [showImport, setShowImport] = useState(false);
  const [showCopy, setShowCopy] = useState(false);
  const [exportError, setExportError] = useState<string | null>(null);
  const [exporting, setExporting] = useState(false);

  const closeRotateKey = useCallback(() => setShowRotateKey(false), []);

  // Copy to clipboard state
  const [copyingSecretId, setCopyingSecretId] = useState<string | null>(null);
  const [copiedSecretId, setCopiedSecretId] = useState<string | null>(null);

  // Fetch vault details
  const {
    data: vault,
    isLoading: vaultLoading,
    error: vaultError,
    refetch: refetchVault,
    isFetching: refetchingVault,
  } = useVault(id || '');

  // Keep it one click away on the taskbar
  useEffect(() => {
    if (vault) rememberVault({ id: vault.id, name: vault.name });
    else if (vaultError instanceof ApiRequestError && vaultError.status === 404) forgetVault(id);
  }, [vault, vaultError, id]);

  // Fetch environments for this vault
  const { data: environments = [], isLoading: envsLoading } = useEnvironments(id || '');

  // Follow ?env= and ?q= from a search result, then drop them from the address bar
  useEffect(() => {
    const wantedEnv = searchParams.get('env');
    const wantedKey = searchParams.get('q');
    if (!wantedEnv && !wantedKey) return;
    if (wantedEnv && environments.some((e) => e.name === wantedEnv)) setActiveEnv(wantedEnv);
    if (wantedKey) setFilter(wantedKey);
    if (!wantedEnv || environments.length > 0) setSearchParams({}, { replace: true });
  }, [searchParams, environments, setSearchParams]);

  // Set activeEnv to first available environment when environments load
  useEffect(() => {
    if (environments.length > 0 && !environments.find((e) => e.name === activeEnv)) {
      setActiveEnv(environments[0].name);
    }
  }, [environments, activeEnv]);

  // Get current environment ID from activeEnv state
  const currentEnvId = environments.find((e) => e.name === activeEnv)?.id;

  // A selection belongs to one environment
  useEffect(() => setSelectedSecrets(new Set()), [currentEnvId]);

  // Fetch secrets for the current environment
  const { data: allSecrets = [], isLoading: secretsLoading } = useSecrets(currentEnvId || '');

  const { canCreate, canEdit, canReveal, canManageMembers } = usePermission(
    vault?.userRole || 'viewer',
  );

  // Mutations
  const createEnvMutation = useCreateEnvironment();
  const deleteSecretMutation = useDeleteSecret();
  const deleteEnvironmentMutation = useDeleteEnvironment();
  const updateVaultMutation = useUpdateVault();
  useDocumentTitle(vault?.name);
  const { toast } = useToast();
  const createSecretMutation = useCreateSecret();
  const updateSecretMutation = useUpdateSecret();

  // Filter secrets
  const secrets = allSecrets.filter(
    (s) =>
      s.keyName.toLowerCase().includes(filter.toLowerCase()) ||
      s.description?.toLowerCase().includes(filter.toLowerCase()),
  );

  const existingEnvs = environments.map((e) => e.name);

  const showFailure = useCallback(
    (title: string) => (error: unknown) => {
      toast({
        title,
        description: error instanceof Error ? error.message : 'Please try again',
        variant: 'destructive',
      });
    },
    [toast],
  );

  const openReveal = (secret: Secret) => {
    revealRequest.current += 1;
    setRevealing(false);
    setRevealedValue(null);
    setRevealSecret(secret);
  };

  const closeReveal = () => {
    revealRequest.current += 1;
    setRevealing(false);
    setRevealSecret(null);
    setRevealedValue(null);
  };

  // Called directly rather than through a mutation, whose cache would keep the value
  const handleReveal = async () => {
    if (!revealSecret) return;
    const request = ++revealRequest.current;
    setRevealing(true);
    try {
      const response = await secretsApi.reveal(revealSecret.id);
      // The dialog was closed or shows another secret by now
      if (request !== revealRequest.current) return;
      setRevealExpiresIn(response.expiresIn);
      setRevealedValue(response.value);
    } catch (error) {
      if (request === revealRequest.current) showFailure('Could not reveal the value')(error);
    } finally {
      if (request === revealRequest.current) setRevealing(false);
    }
  };

  const handleDelete = useCallback(
    (secretId: string) => {
      deleteSecretMutation.mutate(secretId, {
        onSuccess: () => {
          setDeleteConfirm(null);
        },
        onError: (error) => {
          showFailure('Could not delete the secret')(error);
          setDeleteConfirm(null);
        },
      });
    },
    [deleteSecretMutation, showFailure],
  );

  const handleBulkDelete = useCallback(async () => {
    const ids = Array.from(selectedSecrets);
    const failures: string[] = [];
    for (const id of ids) {
      try {
        await deleteSecretMutation.mutateAsync(id);
      } catch {
        failures.push(allSecrets.find((s) => s.id === id)?.keyName ?? id);
      }
    }
    setBulkDeleteConfirm(false);
    setSelectedSecrets(new Set());
    if (failures.length > 0) {
      toast({
        title: 'Some secrets were not deleted',
        description: failures.join(', '),
        variant: 'destructive',
      });
    } else {
      toast({
        title: `Deleted ${ids.length} secret${ids.length === 1 ? '' : 's'}`,
        description: 'The deletions are recorded in the audit log.',
      });
    }
  }, [selectedSecrets, deleteSecretMutation, allSecrets, toast]);

  const handleDeleteEnvironment = useCallback(async () => {
    if (!currentEnvId) return;
    try {
      await deleteEnvironmentMutation.mutateAsync(currentEnvId);
      setDeleteEnvConfirm(false);
      setActiveEnv('');
      toast({ title: `Deleted the ${activeEnv} environment` });
    } catch (err) {
      setDeleteEnvConfirm(false);
      toast({
        title: 'Could not delete the environment',
        description: err instanceof Error ? err.message : 'Please try again',
        variant: 'destructive',
      });
    }
  }, [currentEnvId, deleteEnvironmentMutation, activeEnv, toast]);

  const handleExport = useCallback(async () => {
    if (!currentEnvId) return;
    setExporting(true);
    setExportError(null);
    try {
      const { secrets: values } = await secretsApi.exportEnvironment(currentEnvId);
      downloadText(
        `${vault?.name ?? 'vault'}-${activeEnv}.env`,
        formatDotenv(values.map((s) => [s.key, s.value])),
      );
    } catch (err) {
      setExportError(err instanceof Error ? err.message : 'Export failed');
    } finally {
      setExporting(false);
    }
  }, [currentEnvId, vault?.name, activeEnv]);

  const handleCopySecret = useCallback(
    async (secretId: string) => {
      setCopyingSecretId(secretId);
      try {
        const response = await secretsApi.reveal(secretId);
        await navigator.clipboard.writeText(response.value);
        setCopiedSecretId(secretId);
        setTimeout(() => setCopiedSecretId(null), 2000);
      } catch (error) {
        showFailure('Could not copy the value')(error);
      } finally {
        setCopyingSecretId(null);
      }
    },
    [showFailure],
  );

  const toggleSecretSelection = (secretId: string) => {
    setSelectedSecrets((prev) => {
      const next = new Set(prev);
      if (next.has(secretId)) {
        next.delete(secretId);
      } else {
        next.add(secretId);
      }
      return next;
    });
  };

  const toggleAllSecrets = () => {
    if (selectedSecrets.size === secrets.length) {
      setSelectedSecrets(new Set());
    } else {
      setSelectedSecrets(new Set(secrets.map((s) => s.id)));
    }
  };

  // Loading state
  if (vaultLoading || envsLoading) {
    return (
      <AppLayout>
        <div className="space-y-win-sm">
          <div className="win-border-raised bg-background p-2">
            <div className="flex items-center gap-2 mb-2">
              <Link
                to="/vaults"
                className="text-info hover:underline text-win-body flex items-center gap-1"
              >
                <ChevronLeft size={12} strokeWidth={1.5} />
                Vaults
              </Link>
            </div>
            <LoadingState type="detail" rows={3} />
          </div>
          <Panel>
            <LoadingState type="table" rows={5} columns={6} />
          </Panel>
        </div>
      </AppLayout>
    );
  }

  // Error state
  if (vaultError || !vault) {
    return (
      <AppLayout>
        <div className="space-y-win-sm">
          <div className="win-border-raised bg-background p-2">
            <Link
              to="/vaults"
              className="text-info hover:underline text-win-body flex items-center gap-1"
            >
              <ChevronLeft size={12} strokeWidth={1.5} />
              Vaults
            </Link>
          </div>
          <ErrorMessage
            error={vaultError || new Error('Vault not found')}
            action="load this vault"
            onRetry={() => refetchVault()}
            isRetrying={refetchingVault}
          />
        </div>
      </AppLayout>
    );
  }

  // No environments state - set default to first available environment
  if (environments.length > 0 && !currentEnvId) {
    setActiveEnv(environments[0].name);
  }

  return (
    <AppLayout>
      <div className="space-y-win-sm">
        {/* Breadcrumb & Vault Header */}
        <div className="win-border-raised bg-background p-2">
          <div className="flex items-center gap-2 mb-2">
            <Link
              to="/vaults"
              className="text-info hover:underline text-win-body flex items-center gap-1"
            >
              <ChevronLeft size={12} strokeWidth={1.5} />
              Vaults
            </Link>
            <span className="text-muted-foreground">/</span>
            <span className="text-win-title font-semibold">{vault.name}</span>
            <RoleBadge role={vault.userRole} size="sm" />
          </div>

          <div className="flex flex-wrap items-start justify-between gap-2">
            <div>
              <p className="text-win-body text-muted-foreground">{vault.description}</p>
              <p className="text-win-small text-muted-foreground mt-1">
                {vault.createdBy ? `Created by ${vault.createdBy} on ` : 'Created on '}
                {formatDate(vault.createdAt)} — {vault.organizationName}
              </p>
            </div>
            <div className="w-full sm:w-auto grid grid-cols-3 sm:flex gap-1">
              <PermissionGate permission="canManageMembers" userRole={vault.userRole}>
                <Link to={`/vaults/${id}/access`} className="win-button !min-w-0 shrink-0">
                  <Users size={12} strokeWidth={1.5} aria-hidden="true" />
                  Members
                </Link>
                <Button
                  className="!min-w-0 shrink-0 flex items-center justify-center gap-1"
                  onClick={() => setShowRotateKey(true)}
                  title="Give this vault a new encryption key"
                >
                  <RefreshCw size={12} strokeWidth={1.5} />
                  Rotate Key
                </Button>
              </PermissionGate>
              <PermissionGate permission="canWrite" userRole={vault.userRole}>
                <Button
                  className="!min-w-0 shrink-0 flex items-center justify-center gap-1"
                  onClick={() => setShowEditVault(true)}
                >
                  <Pencil size={12} strokeWidth={1.5} />
                  Edit
                </Button>
              </PermissionGate>
            </div>
          </div>
        </div>

        {/* Environment Tabs */}
        <div className="win-border-raised bg-background">
          {environments.length === 0 ? (
            <div className="p-2">
              <EmptyState
                type="environments"
                actionLabel={canCreate ? 'Add First Environment' : undefined}
                onAction={canCreate ? () => setShowCreateEnv(true) : undefined}
              />
            </div>
          ) : (
            <>
              <div className="flex border-b border-border overflow-x-auto">
                {environments.map((env) => (
                  <button
                    key={env.id}
                    onClick={() => setActiveEnv(env.name)}
                    className={`px-4 py-2 text-win-body border-r border-border flex shrink-0 items-center gap-2 ${
                      activeEnv === env.name
                        ? 'bg-background font-semibold border-b-2 border-b-primary'
                        : 'bg-secondary hover:bg-background'
                    } ${isProductionEnvironment(env.name) ? 'text-warning' : ''}`}
                  >
                    <Layers size={12} strokeWidth={1.5} />
                    {env.name.toUpperCase()}
                    <span className="text-win-small text-muted-foreground">
                      ({env.secretCount || 0})
                    </span>
                  </button>
                ))}
                <PermissionGate permission="canWrite" userRole={vault?.userRole || 'viewer'}>
                  <button
                    onClick={() => setShowCreateEnv(true)}
                    className="px-3 py-2 text-win-body bg-secondary hover:bg-background flex items-center gap-1 text-info"
                  >
                    <Plus size={12} strokeWidth={1.5} />
                    Add
                  </button>
                </PermissionGate>
                <div className="flex-1 border-b border-border" />
                <PermissionGate permission="canWrite" userRole={vault?.userRole || 'viewer'}>
                  <button
                    onClick={() => setDeleteEnvConfirm(true)}
                    disabled={!currentEnvId}
                    className="px-3 py-2 text-win-body bg-secondary hover:bg-background flex items-center gap-1 text-warning disabled:opacity-50"
                    title={`Delete the ${activeEnv} environment and its secrets`}
                  >
                    <Trash2 size={12} strokeWidth={1.5} />
                    Delete Environment
                  </button>
                </PermissionGate>
              </div>

              {/* Production Warning */}
              {isProductionEnvironment(activeEnv) && (
                <div className="bg-warning/10 border-b-2 border-warning px-3 py-2 flex items-center gap-2">
                  <AlertTriangle size={14} className="text-warning" strokeWidth={1.5} />
                  <span className="text-win-body">
                    <strong>PRODUCTION ENVIRONMENT</strong> — Changes affect live systems. All
                    actions are logged.
                  </span>
                </div>
              )}

              {/* Toolbar */}
              <div className="p-2 grid grid-cols-2 sm:flex sm:flex-wrap items-center gap-2 border-b border-border">
                <Input
                  placeholder="Filter secrets..."
                  aria-label="Filter secrets by name"
                  value={filter}
                  onChange={(e) => setFilter(e.target.value)}
                  className="col-span-2 sm:w-[200px]"
                />

                {selectedSecrets.size > 0 && (
                  <div className="col-span-2 flex items-center gap-2 sm:ml-2">
                    <span className="text-win-small text-muted-foreground">
                      {selectedSecrets.size} selected
                    </span>
                    <PermissionGate permission="canWrite" userRole={vault?.userRole || 'viewer'}>
                      <Button
                        className="!min-w-0 flex items-center gap-1 text-warning"
                        onClick={() => setBulkDeleteConfirm(true)}
                      >
                        <Trash2 size={12} strokeWidth={1.5} />
                        Delete
                      </Button>
                    </PermissionGate>
                  </div>
                )}

                <div className="hidden sm:block flex-1" />

                <PermissionGate permission="canWrite" userRole={vault?.userRole || 'viewer'}>
                  <Button
                    className="!min-w-0 shrink-0 flex items-center justify-center gap-1"
                    onClick={() => setShowImport(true)}
                    disabled={!currentEnvId}
                  >
                    <Upload size={12} strokeWidth={1.5} />
                    Import
                  </Button>
                </PermissionGate>

                {ROLE_PERMISSIONS[vault?.userRole ?? 'viewer'].canWrite && (
                  <PermissionGate permission="canReveal" userRole={vault?.userRole || 'viewer'}>
                    <Button
                      className="!min-w-0 shrink-0 flex items-center justify-center gap-1"
                      onClick={() => setShowCopy(true)}
                      disabled={!currentEnvId || environments.length < 2}
                      title="Copy values from another environment of this vault"
                    >
                      <Copy size={12} strokeWidth={1.5} />
                      Copy From
                    </Button>
                  </PermissionGate>
                )}

                <PermissionGate permission="canReveal" userRole={vault?.userRole || 'viewer'}>
                  <Button
                    className="!min-w-0 shrink-0 flex items-center justify-center gap-1"
                    onClick={handleExport}
                    disabled={!currentEnvId || exporting || secrets.length === 0}
                    title="Download every value in this environment as a .env file (audited)"
                  >
                    <Download size={12} strokeWidth={1.5} />
                    {exporting ? 'Exporting...' : 'Export'}
                  </Button>
                </PermissionGate>

                <PermissionGate
                  permission="canManageMembers"
                  userRole={vault?.userRole || 'viewer'}
                >
                  <Button
                    className="!min-w-0 shrink-0 flex items-center justify-center gap-1"
                    onClick={() => setShowTokens(true)}
                    disabled={!currentEnvId}
                  >
                    <KeyRound size={12} strokeWidth={1.5} />
                    Service Tokens
                  </Button>
                </PermissionGate>

                <PermissionGate permission="canWrite" userRole={vault?.userRole || 'viewer'}>
                  <Button
                    className="col-span-2 !min-w-0 shrink-0 flex items-center justify-center gap-1"
                    onClick={() => setShowCreateSecret(true)}
                    disabled={!currentEnvId}
                  >
                    <Plus size={12} strokeWidth={1.5} />
                    Add Secret
                  </Button>
                </PermissionGate>
              </div>

              {/* Secrets Table */}
              {secretsLoading ? (
                <div className="m-2">
                  <LoadingState type="table" rows={3} columns={6} />
                </div>
              ) : secrets.length === 0 ? (
                <div className="m-2">
                  {currentEnvId ? (
                    <EmptyState
                      type="secrets"
                      actionLabel={canCreate ? 'Add First Secret' : undefined}
                      onAction={canCreate ? () => setShowCreateSecret(true) : undefined}
                    />
                  ) : (
                    <EmptyState
                      type="environments"
                      actionLabel={canCreate ? 'Create Environment First' : undefined}
                      onAction={canCreate ? () => setShowCreateEnv(true) : undefined}
                    />
                  )}
                </div>
              ) : (
                <div className="relative win-border-sunken bg-input m-2 overflow-x-auto">
                  <table className="w-full min-w-[760px] text-win-body">
                    <thead>
                      <tr className="bg-secondary border-b border-border">
                        <th className="w-[30px] px-2 py-1">
                          <input
                            type="checkbox"
                            checked={selectedSecrets.size === secrets.length && secrets.length > 0}
                            onChange={toggleAllSecrets}
                            className="win-checkbox"
                            aria-label="Select all secrets in this environment"
                          />
                        </th>
                        <th className="text-left px-2 py-1 font-semibold">Name</th>
                        <th className="text-left px-2 py-1 font-semibold w-[160px]">
                          Last Updated
                        </th>
                        <th className="text-left px-2 py-1 font-semibold w-[100px]">Rotation</th>
                        <th className="text-left px-2 py-1 font-semibold w-[100px]">Expires</th>
                        <th className="text-left px-2 py-1 font-semibold w-[80px]">Labels</th>
                        <th className="w-[120px]">Actions</th>
                      </tr>
                    </thead>
                    <tbody>
                      {secrets.map((secret, idx) => {
                        const rotation = secret.rotationPolicy
                          ? rotationStatus(secret.rotationPolicy.nextRotationAt)
                          : null;

                        return (
                          <tr
                            key={secret.id}
                            className={`border-b border-border/50 ${
                              idx % 2 === 1 ? 'bg-background' : ''
                            } ${selectedSecrets.has(secret.id) ? 'bg-primary/10' : ''}`}
                          >
                            <td className="px-2 py-1">
                              <input
                                type="checkbox"
                                checked={selectedSecrets.has(secret.id)}
                                onChange={() => toggleSecretSelection(secret.id)}
                                className="win-checkbox"
                                aria-label={`Select ${secret.keyName}`}
                              />
                            </td>
                            <td className="px-2 py-1">
                              <div className="font-mono font-semibold">{secret.keyName}</div>
                              {secret.description && (
                                <div className="text-win-small text-muted-foreground">
                                  {secret.description}
                                </div>
                              )}
                            </td>
                            <td className="px-2 py-1 text-win-small">
                              <div>
                                {formatDateTime(secret.lastUpdatedAt ?? secret.updatedAt ?? '')}
                              </div>
                              <div className="text-muted-foreground">{secret.lastUpdatedBy}</div>
                            </td>
                            <td className="px-2 py-1">
                              {secret.rotationPolicy && rotation ? (
                                <div
                                  className={`flex flex-col ${rotation.state === 'overdue' ? 'text-destructive font-semibold' : rotation.state === 'due' ? 'text-warning font-semibold' : ''}`}
                                  title={`Every ${secret.rotationPolicy.intervalDays} days; next rotation ${new Date(secret.rotationPolicy.nextRotationAt).toLocaleDateString()}`}
                                >
                                  <span className="flex items-center gap-1">
                                    <RefreshCw size={10} strokeWidth={1.5} />
                                    {secret.rotationPolicy.intervalDays}d
                                  </span>
                                  <span className="text-win-small">{rotation.label}</span>
                                </div>
                              ) : (
                                <span className="text-muted-foreground">—</span>
                              )}
                            </td>
                            <td className="px-2 py-1">
                              <ExpiryBadge expiresAt={secret.expiresAt} />
                            </td>
                            <td className="px-2 py-1">
                              {secret.metadata && Object.keys(secret.metadata).length > 0 ? (
                                <div className="flex items-center gap-1">
                                  <Tag size={10} strokeWidth={1.5} />
                                  <span>{Object.keys(secret.metadata).length}</span>
                                </div>
                              ) : (
                                <span className="text-muted-foreground">—</span>
                              )}
                            </td>
                            <td className="px-2 py-1">
                              <div className="flex gap-1">
                                <PermissionGate
                                  permission="canReveal"
                                  userRole={vault?.userRole || 'viewer'}
                                >
                                  <button
                                    onClick={() => {
                                      openReveal(secret);
                                      setRevealedValue(null);
                                    }}
                                    className="win-button !min-w-0 !px-1 !py-[2px]"
                                    title="Reveal"
                                  >
                                    <Eye size={12} />
                                  </button>
                                </PermissionGate>
                                <PermissionGate
                                  permission="canReveal"
                                  userRole={vault?.userRole || 'viewer'}
                                >
                                  <button
                                    onClick={() => handleCopySecret(secret.id)}
                                    disabled={copyingSecretId === secret.id}
                                    className="win-button !min-w-0 !px-1 !py-[2px]"
                                    title={
                                      copiedSecretId === secret.id ? 'Copied!' : 'Copy to clipboard'
                                    }
                                  >
                                    {copyingSecretId === secret.id ? (
                                      <Loader2 size={12} className="animate-spin" />
                                    ) : copiedSecretId === secret.id ? (
                                      <Check size={12} className="text-success" />
                                    ) : (
                                      <Copy size={12} />
                                    )}
                                  </button>
                                </PermissionGate>
                                <button
                                  onClick={() => setHistorySecret(secret)}
                                  className="win-button !min-w-0 !px-1 !py-[2px]"
                                  title={`History (version ${secret.version})`}
                                  aria-label={`History of ${secret.keyName}`}
                                >
                                  <History size={12} />
                                </button>
                                <PermissionGate
                                  permission="canWrite"
                                  userRole={vault?.userRole || 'viewer'}
                                >
                                  <button
                                    onClick={() => setEditSecret(secret)}
                                    className="win-button !min-w-0 !px-1 !py-[2px]"
                                    title="Edit"
                                  >
                                    <Pencil size={12} />
                                  </button>
                                </PermissionGate>
                                <PermissionGate
                                  permission="canWrite"
                                  userRole={vault?.userRole || 'viewer'}
                                >
                                  <button
                                    onClick={() => setDeleteConfirm(secret.id)}
                                    className="win-button !min-w-0 !px-1 !py-[2px]"
                                    title="Delete"
                                  >
                                    <Trash2 size={12} />
                                  </button>
                                </PermissionGate>
                              </div>
                            </td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              )}

              {/* Status Bar */}
              <div className="px-2 py-1 border-t border-border text-win-small text-muted-foreground flex justify-between">
                <span>
                  {secrets.length} {secrets.length === 1 ? 'secret' : 'secrets'} in {activeEnv}
                </span>
              </div>
            </>
          )}
        </div>
      </div>

      {/* Reveal Secret Dialog */}
      <VaultFormDialog
        isOpen={showEditVault}
        vault={vault}
        onClose={() => setShowEditVault(false)}
        onSave={(data) => {
          if (!id) return;
          updateVaultMutation.mutate(
            { id, data },
            {
              onSuccess: () => setShowEditVault(false),
              onError: (error) =>
                toast({
                  title: 'Could not save the vault',
                  description: error instanceof Error ? error.message : 'Please try again',
                  variant: 'destructive',
                }),
            },
          );
        }}
      />

      {showCopy && currentEnvId && (
        <CopySecretsDialog
          environments={environments}
          targetEnvId={currentEnvId}
          targetName={activeEnv}
          onClose={() => setShowCopy(false)}
        />
      )}

      {showImport && currentEnvId && (
        <ImportEnvDialog
          envId={currentEnvId}
          environmentName={activeEnv}
          onClose={() => setShowImport(false)}
        />
      )}

      {historySecret && (
        <SecretHistoryDialog
          secret={historySecret}
          canReveal={ROLE_PERMISSIONS[vault?.userRole ?? 'viewer'].canReveal}
          canRestore={ROLE_PERMISSIONS[vault?.userRole ?? 'viewer'].canWrite}
          onClose={() => setHistorySecret(null)}
        />
      )}

      <RevealSecretDialog
        isOpen={!!revealSecret}
        secretName={revealSecret?.keyName || ''}
        expiresAt={revealSecret?.expiresAt}
        secretValue={revealedValue}
        expiresIn={revealExpiresIn}
        isLoading={revealing}
        onClose={closeReveal}
        onReveal={handleReveal}
      />

      {/* Delete Confirmation Dialog */}
      <ConfirmDialog
        isOpen={!!deleteConfirm}
        title="Delete Secret"
        message="Deleting this secret removes it and its history from the environment. This cannot be undone and is recorded in the audit log."
        type="error"
        confirmLabel="Delete"
        confirmText={allSecrets.find((s) => s.id === deleteConfirm)?.keyName}
        confirmTextLabel="key name"
        onConfirm={() => deleteConfirm && handleDelete(deleteConfirm)}
        onCancel={() => setDeleteConfirm(null)}
      />

      <ConfirmDialog
        isOpen={bulkDeleteConfirm}
        title="Delete Secrets"
        message={`Deleting ${selectedSecrets.size} secret${selectedSecrets.size === 1 ? '' : 's'} from ${activeEnv} cannot be undone. Every deletion is recorded in the audit log.`}
        type="error"
        confirmLabel="Delete"
        confirmText={`delete ${selectedSecrets.size}`}
        confirmTextLabel="phrase"
        onConfirm={handleBulkDelete}
        onCancel={() => setBulkDeleteConfirm(false)}
      />

      <ConfirmDialog
        isOpen={deleteEnvConfirm}
        title="Delete Environment"
        message={`Deleting ${activeEnv} removes the environment and all ${allSecrets.length} secret${allSecrets.length === 1 ? '' : 's'} in it. This cannot be undone.`}
        type="error"
        confirmLabel="Delete Environment"
        confirmText={activeEnv}
        confirmTextLabel="environment name"
        onConfirm={handleDeleteEnvironment}
        onCancel={() => setDeleteEnvConfirm(false)}
      />

      {/* Create/Edit Secret Dialog */}
      <SecretFormDialog
        isOpen={showCreateSecret || !!editSecret}
        secret={editSecret}
        onClose={() => {
          setShowCreateSecret(false);
          setEditSecret(null);
        }}
        onSave={(data) => {
          if (!currentEnvId) return;

          if (editSecret) {
            // Update existing secret; the key name cannot change, so it is not sent
            const { keyName, ...update } = data;
            updateSecretMutation.mutate(
              { id: editSecret.id, data: update },
              {
                onSuccess: () => {
                  setEditSecret(null);
                },
                onError: showFailure('Could not save the secret'),
              },
            );
          } else {
            // Create new secret
            createSecretMutation.mutate(
              { envId: currentEnvId, data },
              {
                onSuccess: () => {
                  setShowCreateSecret(false);
                },
                onError: showFailure('Could not create the secret'),
              },
            );
          }
        }}
      />

      {/* Create Environment Dialog */}
      <EnvironmentFormDialog
        isOpen={showCreateEnv}
        existingEnvs={existingEnvs}
        onClose={() => setShowCreateEnv(false)}
        onSave={(data) => {
          if (!id) return;
          createEnvMutation.mutate(
            { vaultId: id, data },
            {
              onSuccess: (created) => {
                setShowCreateEnv(false);
                // Show the environment that was just created
                setActiveEnv(created.name);
              },
              onError: showFailure('Could not create the environment'),
            },
          );
        }}
      />
      {vault && currentEnvId && (
        <ServiceTokensDialog
          isOpen={showTokens}
          vaultName={vault.name}
          environmentId={currentEnvId}
          environmentName={activeEnv}
          onClose={() => setShowTokens(false)}
        />
      )}
      <RotateKeyDialog vault={vault} isOpen={showRotateKey} onClose={closeRotateKey} />
    </AppLayout>
  );
};

/** Keyed by vault: a selection, filter or open dialog must never carry over to another vault. */
export const VaultPage = () => {
  const { id = '' } = useParams<{ id: string }>();
  return <VaultView key={id} id={id} />;
};

export default VaultPage;
