import { useState, useCallback, useEffect, useMemo, useRef } from 'react';
import type { KeyboardEvent, ReactNode } from 'react';
import { useParams, Link, useSearchParams } from 'react-router-dom';
import { AppLayout } from '@/components/AppLayout';
import { Button, Input } from '@/components/win95';
import { ConfirmDialog } from '@/components/ConfirmDialog';
import { SecretFormDialog } from '@/components/SecretFormDialog';
import { VaultFormDialog } from '@/components/VaultFormDialog';
import { EnvironmentFormDialog } from '@/components/EnvironmentFormDialog';
import { RevealSecretDialog } from '@/components/RevealSecretDialog';
import { SecretHistoryDialog } from '@/components/SecretHistoryDialog';
import { ImportEnvDialog } from '@/components/ImportEnvDialog';
import { CopySecretsDialog } from '@/components/CopySecretsDialog';
import { formatDotenv } from '@/lib/dotenv';
import { downloadText } from '@/lib/download';
import { ApiRequestError, secretsApi } from '@/lib/api-client';
import { forgetVault, rememberVault } from '@/lib/recent-vaults';
import { classifyHealth, compareUrgency, describeHealth, needsAttention } from '@/lib/health-map';
import type { HealthDates } from '@/lib/health-map';
import { VaultDisk } from '@/components/health/VaultDisk';
import { useHealthMap } from '@/hooks/use-dashboard';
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
  Pencil,
  Trash2,
  AlertTriangle,
  ChevronLeft,
  Database,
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

/** What the health map would say about a secret listed here. */
const healthOf = (secret: Secret): HealthDates => {
  const expiresAt = secret.expiresAt ?? null;
  const rotationDueAt = secret.rotationPolicy?.nextRotationAt ?? null;
  return { expiresAt, rotationDueAt, state: classifyHealth(expiresAt, rotationDueAt) };
};

interface RowButtonProps {
  label: string;
  keyName: string;
  onClick: () => void;
  disabled?: boolean;
  children: ReactNode;
}

const RowButton = ({ label, keyName, onClick, disabled, children }: RowButtonProps) => (
  <button
    type="button"
    onClick={onClick}
    disabled={disabled}
    className="win-button row-button"
    title={label}
    aria-label={`${label} ${keyName}`}
  >
    {children}
  </button>
);

const VaultView = ({ id }: { id: string }) => {
  const [chosenEnv, setActiveEnv] = useState<EnvironmentName>('');
  const [searchParams, setSearchParams] = useSearchParams();
  // A search result links here with the environment and key name it matched
  const [filter, setFilter] = useState('');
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
  const [deletingEnv, setDeletingEnv] = useState(false);
  // These go up when a confirmation is dismissed or the page is left, which stops whatever has not
  // been sent yet
  const deleteEnvAttempt = useRef(0);
  const bulkAttempt = useRef(0);
  useEffect(
    () => () => {
      deleteEnvAttempt.current += 1;
      bulkAttempt.current += 1;
    },
    [],
  );
  const [bulkDeleting, setBulkDeleting] = useState(false);
  const [bulkDeleteConfirm, setBulkDeleteConfirm] = useState(false);
  const [editSecret, setEditSecret] = useState<Secret | null>(null);
  const [showCreateSecret, setShowCreateSecret] = useState(false);
  const [showCreateEnv, setShowCreateEnv] = useState(false);
  const [showEditVault, setShowEditVault] = useState(false);
  const [showRotateKey, setShowRotateKey] = useState(false);
  const [showTokens, setShowTokens] = useState(false);
  const [showImport, setShowImport] = useState(false);
  const [showCopy, setShowCopy] = useState(false);
  // A gap in the block strip was chosen: the new secret starts with that key
  const [newKeyName, setNewKeyName] = useState('');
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

  const { toast } = useToast();

  // Keep it one click away on the taskbar
  useEffect(() => {
    if (vault) rememberVault({ id: vault.id, name: vault.name });
    else if (vaultError instanceof ApiRequestError && vaultError.status === 404) forgetVault(id);
  }, [vault, vaultError, id]);

  // Fetch environments for this vault
  const {
    data: environments = [],
    // Not isLoading, which is false while a first request waits for the connection
    isPending: envsLoading,
    isSuccess: envsLoaded,
    error: envsError,
    refetch: refetchEnvs,
    isFetching: refetchingEnvs,
  } = useEnvironments(id || '');

  // The chosen environment, or the first while that one does not exist
  const activeEnv =
    environments.find((e) => e.name === chosenEnv)?.name ?? environments[0]?.name ?? '';

  // Follow ?env= and ?q= from a link, then drop them from the address bar. A list kept from an
  // earlier visit can miss a new environment or still hold a deleted one, so wait for a fresh one;
  // showing another environment instead could hand over the wrong value for the same key
  const wantedEnv = searchParams.get('env');
  const wantedKey = searchParams.get('q');
  const linkFound = !wantedEnv || environments.some((e) => e.name === wantedEnv);
  const link = `${wantedEnv}?${wantedKey}`;
  const [checkedLink, setCheckedLink] = useState<string | null>(null);
  const [linkTry, setLinkTry] = useState(0);
  const [failedLink, setFailedLink] = useState<string | null>(null);
  // After a failure, any later success counts: the list also refreshes by itself on reconnecting
  const recovered = failedLink === link && envsLoaded && !refetchingEnvs;
  const linkPending = !!wantedEnv && checkedLink !== link && !recovered;
  useEffect(() => {
    if (!wantedEnv) return;
    let current = true;
    // Joins the request that opening the page has already started
    refetchEnvs({ cancelRefetch: false }).then(({ isError }) => {
      if (!current) return;
      if (isError) setFailedLink(link);
      else setCheckedLink(link);
    });
    return () => {
      current = false;
      setCheckedLink(null);
      setFailedLink(null);
    };
  }, [wantedEnv, link, linkTry, refetchEnvs]);
  useEffect(() => {
    if ((!wantedEnv && !wantedKey) || linkPending) return;
    if (linkFound) {
      if (wantedEnv) setActiveEnv(wantedEnv);
      if (wantedKey) setFilter(wantedKey);
    } else {
      toast({
        title: `This vault has no ${wantedEnv} environment`,
        description: 'The link may be old, or the environment was deleted.',
        variant: 'destructive',
      });
    }
    setSearchParams({}, { replace: true });
  }, [wantedEnv, wantedKey, linkFound, linkPending, setSearchParams, toast]);

  // Get current environment ID from activeEnv state
  const currentEnvId = environments.find((e) => e.name === activeEnv)?.id;

  // A selection belongs to the rows it was made in
  useEffect(() => setSelectedSecrets(new Set()), [currentEnvId, filter]);

  // Fetch secrets for the current environment
  const {
    data: secretList,
    isLoading: secretsLoading,
    error: secretsError,
    refetch: refetchSecrets,
    isFetching: refetchingSecrets,
  } = useSecrets(currentEnvId || '');
  const allSecrets = useMemo(() => secretList ?? [], [secretList]);
  // A list kept from an earlier visit is not proof of what is there now
  const secretsKnown = !!secretList && !secretsError;

  const { canCreate, canEdit, canReveal } = usePermission(vault?.userRole || 'viewer');

  // Mutations
  const createEnvMutation = useCreateEnvironment();
  const deleteSecretMutation = useDeleteSecret();
  const deleteEnvironmentMutation = useDeleteEnvironment();
  const updateVaultMutation = useUpdateVault();
  useDocumentTitle(vault?.name);
  const createSecretMutation = useCreateSecret();
  const updateSecretMutation = useUpdateSecret();

  // Most urgent first, then by name
  const secrets = allSecrets
    .filter(
      (s) =>
        s.keyName.toLowerCase().includes(filter.toLowerCase()) ||
        s.description?.toLowerCase().includes(filter.toLowerCase()),
    )
    .map((secret) => ({ ...secret, health: healthOf(secret) }))
    .sort((a, b) => compareUrgency(a.health, b.health) || a.keyName.localeCompare(b.keyName));

  // Never act on a row that is not on screen
  const selected = secrets.filter((s) => selectedSecrets.has(s.id));
  const allSelected = secrets.length > 0 && selected.length === secrets.length;

  // The same answer the dashboard shows; null when the API is older than this page
  const { data: healthMap, isError: healthMapFailed } = useHealthMap(vault?.organizationId);
  // The map can lag behind the list of environments, and a deleted one must not leave its keys
  const vaultHealth =
    healthMap?.secrets.filter(
      (s) => s.vaultId === id && environments.some((e) => e.id === s.environmentId),
    ) ?? [];
  const secretTotal = environments.reduce((sum, env) => sum + (env.secretCount || 0), 0);
  // The API cuts a very large map short, and a key it left out must not be drawn as missing
  const mapCoversVault =
    !!healthMap &&
    (healthMap.secrets.length >= healthMap.total || vaultHealth.length >= secretTotal);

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

  const handleBulkDelete = async () => {
    const attempt = ++bulkAttempt.current;
    setBulkDeleting(true);
    let deleted = 0;
    const ids = selected.map((s) => s.id);
    const failures: string[] = [];
    for (const id of ids) {
      if (attempt !== bulkAttempt.current) break;
      try {
        await deleteSecretMutation.mutateAsync(id);
        deleted += 1;
      } catch {
        failures.push(allSecrets.find((s) => s.id === id)?.keyName ?? id);
      }
    }
    setBulkDeleting(false);
    setBulkDeleteConfirm(false);
    setSelectedSecrets(new Set());
    if (attempt !== bulkAttempt.current) {
      toast({
        title: `Stopped after ${deleted} of ${ids.length}`,
        description: 'Secrets already deleted cannot be brought back.',
      });
    } else if (failures.length > 0) {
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
  };

  const handleDeleteEnvironment = useCallback(async () => {
    if (!currentEnvId) return;
    // The confirmation named a number of secrets; it has to be the number there is now
    const attempt = ++deleteEnvAttempt.current;
    setDeletingEnv(true);
    const { data: now, isError } = await refetchSecrets();
    if (attempt !== deleteEnvAttempt.current) return;
    if (isError || now?.length !== allSecrets.length) {
      setDeletingEnv(false);
      toast({
        title: 'Nothing was deleted',
        description: isError
          ? 'The secrets in this environment could not be checked. Try again.'
          : `The secrets in ${activeEnv} have changed. Check the new number, then confirm again.`,
        variant: 'destructive',
      });
      return;
    }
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
    } finally {
      setDeletingEnv(false);
    }
  }, [
    currentEnvId,
    deleteEnvironmentMutation,
    activeEnv,
    toast,
    refetchSecrets,
    allSecrets.length,
  ]);

  const handleExport = useCallback(async () => {
    if (!currentEnvId) return;
    setExporting(true);
    try {
      const { secrets: values } = await secretsApi.exportEnvironment(currentEnvId);
      downloadText(
        `${vault?.name ?? 'vault'}-${activeEnv}.env`,
        formatDotenv(values.map((s) => [s.key, s.value])),
      );
    } catch (err) {
      showFailure('Could not export this environment')(err);
    } finally {
      setExporting(false);
    }
  }, [currentEnvId, vault?.name, activeEnv, showFailure]);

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
    if (allSelected) {
      setSelectedSecrets(new Set());
    } else {
      setSelectedSecrets(new Set(secrets.map((s) => s.id)));
    }
  };

  const back = (
    <Link to="/vaults" className="inline-flex min-h-[24px] items-center gap-1 text-info underline">
      <ChevronLeft size={12} strokeWidth={1.5} aria-hidden="true" />
      Vaults
    </Link>
  );

  // Loading state
  if (vaultLoading || envsLoading || (linkPending && !envsError)) {
    return (
      <AppLayout title="Vault" icon={Database} description={back}>
        <LoadingState type="table" rows={5} columns={6} />
      </AppLayout>
    );
  }

  // Error state
  if (vaultError || !vault || (envsError && (environments.length === 0 || linkPending))) {
    return (
      <AppLayout title="Vault" icon={Database} description={back}>
        <ErrorMessage
          error={vaultError || envsError || new Error('Vault not found')}
          action="load this vault"
          onRetry={() => {
            refetchVault();
            if (linkPending) setLinkTry((n) => n + 1);
            else refetchEnvs();
          }}
          isRetrying={refetchingVault || refetchingEnvs}
        />
      </AppLayout>
    );
  }

  const production = isProductionEnvironment(activeEnv);

  const onTabKeyDown = (event: KeyboardEvent<HTMLElement>) => {
    const index = environments.findIndex((env) => env.name === activeEnv);
    const last = environments.length - 1;
    const targets: Record<string, number> = {
      ArrowRight: index === last ? 0 : index + 1,
      ArrowLeft: index <= 0 ? last : index - 1,
      Home: 0,
      End: last,
    };
    if (!(event.key in targets)) return;
    event.preventDefault();
    const target = environments[targets[event.key]];
    setActiveEnv(target.name);
    document.getElementById(`env-tab-${target.id}`)?.focus();
  };

  return (
    <AppLayout
      title={vault.name}
      icon={Database}
      description={
        <>
          <span className="flex items-center gap-2">
            {back}
            <RoleBadge role={vault.userRole} size="sm" />
          </span>
          {vault.description && <p className="mt-1 text-foreground">{vault.description}</p>}
          <p className="mt-1">
            {vault.createdBy ? `Created by ${vault.createdBy} on ` : 'Created on '}
            {formatDate(vault.createdAt)}, {vault.organizationName}
          </p>
        </>
      }
      actions={
        <>
          <PermissionGate permission="canManageMembers" userRole={vault.userRole}>
            <Link to={`/vaults/${id}/access`} className="win-button !min-w-0">
              <Users size={12} strokeWidth={1.5} aria-hidden="true" />
              Members
            </Link>
            <Button
              className="!min-w-0 flex items-center gap-1"
              onClick={() => setShowRotateKey(true)}
              title="Give this vault a new encryption key"
            >
              <RefreshCw size={12} strokeWidth={1.5} aria-hidden="true" />
              Rotate Key
            </Button>
          </PermissionGate>
          <PermissionGate permission="canWrite" userRole={vault.userRole}>
            <Button
              className="!min-w-0 flex items-center gap-1"
              onClick={() => setShowEditVault(true)}
            >
              <Pencil size={12} strokeWidth={1.5} aria-hidden="true" />
              Edit
            </Button>
          </PermissionGate>
        </>
      }
    >
      <div className="space-y-win-sm">
        {vaultHealth.length > 0 && mapCoversVault && (
          <VaultDisk
            environments={environments}
            secrets={vaultHealth}
            activeEnvironment={activeEnv}
            onOpen={(environment, keyName) => {
              setActiveEnv(environment);
              setFilter(keyName);
            }}
            onAdd={
              canCreate && !healthMapFailed
                ? (environment, keyName) => {
                    setActiveEnv(environment);
                    setNewKeyName(keyName);
                    setShowCreateSecret(true);
                  }
                : undefined
            }
          />
        )}

        {/* Environments */}
        <div className="win-border-groove">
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
              <div className="flex items-end gap-1 px-2 pt-2">
                <div
                  role="tablist"
                  aria-label="Environments"
                  className="env-tabs"
                  onKeyDown={onTabKeyDown}
                >
                  {environments.map((env) => (
                    <button
                      key={env.id}
                      id={`env-tab-${env.id}`}
                      role="tab"
                      aria-selected={activeEnv === env.name}
                      aria-controls="environment-panel"
                      tabIndex={activeEnv === env.name ? 0 : -1}
                      onClick={() => setActiveEnv(env.name)}
                      className={`env-tab ${isProductionEnvironment(env.name) ? 'text-warning' : ''}`}
                    >
                      <Layers size={12} strokeWidth={1.5} aria-hidden="true" />
                      {env.name}
                      <span className="text-muted-foreground">({env.secretCount || 0})</span>
                    </button>
                  ))}
                </div>
                <PermissionGate permission="canWrite" userRole={vault.userRole}>
                  <Button
                    onClick={() => setShowCreateEnv(true)}
                    className="!min-w-0 mb-1 flex shrink-0 items-center gap-1"
                    aria-label="Add environment"
                  >
                    <Plus size={12} strokeWidth={1.5} aria-hidden="true" />
                    Add
                  </Button>
                </PermissionGate>
              </div>

              <div
                role="tabpanel"
                id="environment-panel"
                aria-labelledby={currentEnvId ? `env-tab-${currentEnvId}` : undefined}
                className="border-t border-border"
              >
                {/* Production Warning */}
                {production && (
                  <p className="flex items-center justify-center gap-2 border-b border-warning bg-warning/10 px-3 py-2">
                    <AlertTriangle
                      size={14}
                      className="shrink-0 text-warning"
                      strokeWidth={1.5}
                      aria-hidden="true"
                    />
                    <span>
                      <strong>This is production.</strong> Changes affect live systems, and every
                      action is logged.
                    </span>
                  </p>
                )}

                {/* Toolbar */}
                <div className="p-2 grid grid-cols-2 sm:flex sm:flex-wrap items-center gap-2 border-b border-border">
                  <Input
                    placeholder="Filter secrets..."
                    aria-label="Filter secrets by name"
                    value={filter}
                    onChange={(e) => setFilter(e.target.value)}
                    className="col-span-2 sm:min-w-[120px] sm:max-w-[200px] sm:flex-1"
                  />

                  {selected.length > 0 && (
                    <div className="col-span-2 flex items-center gap-2 sm:ml-2">
                      <span className="text-win-small text-muted-foreground">
                        {selected.length} selected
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
                      <Upload size={12} strokeWidth={1.5} aria-hidden="true" />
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
                      disabled={!currentEnvId || exporting || allSecrets.length === 0}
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

                {secretsError && allSecrets.length > 0 && (
                  <p
                    role="alert"
                    className="flex flex-wrap items-center gap-2 border-b border-border px-2 py-1 text-warning"
                  >
                    This list could not be refreshed and may be out of date.
                    <Button
                      className="!min-w-0"
                      onClick={() => refetchSecrets()}
                      disabled={refetchingSecrets}
                    >
                      Try Again
                    </Button>
                  </p>
                )}

                {/* Secrets Table */}
                {secretsLoading ? (
                  <div className="m-2">
                    <LoadingState type="table" rows={3} columns={6} />
                  </div>
                ) : !secretsKnown && allSecrets.length === 0 ? (
                  <div className="m-2">
                    <ErrorMessage
                      error={secretsError}
                      action={`load the secrets in ${activeEnv}`}
                      onRetry={() => refetchSecrets()}
                      isRetrying={refetchingSecrets}
                    />
                  </div>
                ) : allSecrets.length > 0 && secrets.length === 0 ? (
                  <div className="m-2 win-border-sunken bg-input px-2 py-6 text-center">
                    <p className="mb-2">
                      No secret in {activeEnv} matches <strong>{filter}</strong>.
                    </p>
                    <Button onClick={() => setFilter('')}>Clear filter</Button>
                  </div>
                ) : secrets.length === 0 ? (
                  <div className="m-2">
                    <EmptyState
                      type="secrets"
                      actionLabel={canCreate ? 'Add First Secret' : undefined}
                      onAction={canCreate ? () => setShowCreateSecret(true) : undefined}
                    />
                  </div>
                ) : (
                  <div className="m-2 win-border-sunken bg-input">
                    <table className="secrets-table w-full text-win-body">
                      <thead>
                        <tr className="bg-secondary border-b border-border text-left">
                          <th className="w-[30px] px-2 py-1">
                            <input
                              type="checkbox"
                              checked={allSelected}
                              onChange={toggleAllSecrets}
                              className="win-checkbox"
                              aria-label="Select all secrets in this environment"
                            />
                          </th>
                          <th className="px-2 py-1 font-semibold">Name</th>
                          <th className="px-2 py-1 font-semibold w-[220px]">Next due</th>
                          <th className="hidden lg:table-cell px-2 py-1 font-semibold w-[190px]">
                            Last updated
                          </th>
                          <th className="px-2 py-1 font-semibold w-[170px]">Actions</th>
                        </tr>
                      </thead>
                      <tbody>
                        {secrets.map((secret, idx) => (
                          <tr
                            key={secret.id}
                            className={`border-b border-border/50 ${
                              selectedSecrets.has(secret.id)
                                ? 'bg-primary/10'
                                : idx % 2 === 1
                                  ? 'bg-secondary/40'
                                  : ''
                            }`}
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
                              <div className="font-mono font-semibold break-all">
                                {secret.keyName}
                              </div>
                              {secret.description && (
                                <div className="text-muted-foreground">{secret.description}</div>
                              )}
                              {secret.metadata && Object.keys(secret.metadata).length > 0 && (
                                <div className="flex items-start gap-1 text-muted-foreground">
                                  <Tag
                                    size={10}
                                    strokeWidth={1.5}
                                    className="mt-[3px] shrink-0"
                                    aria-label="Labels"
                                  />
                                  <span className="break-all">
                                    {Object.entries(secret.metadata)
                                      .map(([key, value]) => `${key}: ${value}`)
                                      .join(', ')}
                                  </span>
                                </div>
                              )}
                            </td>
                            <td className="px-2 py-1">
                              <span
                                className={`flex items-center gap-2 ${needsAttention(secret.health) ? 'font-semibold' : ''}`}
                                title={
                                  secret.rotationPolicy
                                    ? `Rotates every ${secret.rotationPolicy.intervalDays} days`
                                    : undefined
                                }
                              >
                                <span
                                  className="health-swatch"
                                  data-state={secret.health.state}
                                  aria-hidden="true"
                                />
                                {describeHealth(secret.health)}
                              </span>
                            </td>
                            <td className="hidden lg:table-cell px-2 py-1">
                              <div>
                                {formatDateTime(secret.lastUpdatedAt ?? secret.updatedAt ?? '')}
                              </div>
                              <div className="text-muted-foreground break-all">
                                {secret.lastUpdatedBy}
                              </div>
                            </td>
                            <td className="px-2 py-1">
                              <div className="flex gap-1">
                                {canReveal && (
                                  <RowButton
                                    label="Reveal"
                                    keyName={secret.keyName}
                                    onClick={() => openReveal(secret)}
                                  >
                                    <Eye size={12} aria-hidden="true" />
                                  </RowButton>
                                )}
                                {canReveal && (
                                  <RowButton
                                    label={copiedSecretId === secret.id ? 'Copied' : 'Copy'}
                                    keyName={secret.keyName}
                                    onClick={() => handleCopySecret(secret.id)}
                                    disabled={copyingSecretId === secret.id}
                                  >
                                    {copyingSecretId === secret.id ? (
                                      <Loader2
                                        size={12}
                                        className="animate-spin"
                                        aria-hidden="true"
                                      />
                                    ) : copiedSecretId === secret.id ? (
                                      <Check
                                        size={12}
                                        className="text-success"
                                        aria-hidden="true"
                                      />
                                    ) : (
                                      <Copy size={12} aria-hidden="true" />
                                    )}
                                  </RowButton>
                                )}
                                <RowButton
                                  label="History"
                                  keyName={secret.keyName}
                                  onClick={() => setHistorySecret(secret)}
                                >
                                  <History size={12} aria-hidden="true" />
                                </RowButton>
                                {canEdit && (
                                  <RowButton
                                    label="Edit"
                                    keyName={secret.keyName}
                                    onClick={() => setEditSecret(secret)}
                                  >
                                    <Pencil size={12} aria-hidden="true" />
                                  </RowButton>
                                )}
                                {canEdit && (
                                  <RowButton
                                    label="Delete"
                                    keyName={secret.keyName}
                                    onClick={() => setDeleteConfirm(secret.id)}
                                  >
                                    <Trash2 size={12} aria-hidden="true" />
                                  </RowButton>
                                )}
                              </div>
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}

                <div className="flex min-h-[34px] items-center justify-between gap-2 border-t border-border px-2 py-1">
                  <span role="status">
                    {!secretsKnown
                      ? secretsLoading
                        ? 'Loading secrets...'
                        : `Secrets in ${activeEnv} could not be loaded`
                      : filter
                        ? `${secrets.length} of ${allSecrets.length} ${allSecrets.length === 1 ? 'secret' : 'secrets'} in ${activeEnv}`
                        : `${allSecrets.length} ${allSecrets.length === 1 ? 'secret' : 'secrets'} in ${activeEnv}`}
                  </span>
                  <PermissionGate permission="canWrite" userRole={vault.userRole}>
                    <Button
                      onClick={() => setDeleteEnvConfirm(true)}
                      // Its confirmation says how many secrets go with it, so that must be known
                      disabled={!secretsKnown || refetchingSecrets}
                      className="!min-w-0 flex shrink-0 items-center gap-1 text-warning"
                      title={`Delete the ${activeEnv} environment and its secrets`}
                    >
                      <Trash2 size={12} strokeWidth={1.5} aria-hidden="true" />
                      Delete Environment
                    </Button>
                  </PermissionGate>
                </div>
              </div>
            </>
          )}
        </div>
      </div>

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
        vaultName={vault.name}
        environmentName={activeEnv}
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
        isBusy={deleteSecretMutation.isPending}
        onConfirm={() => deleteConfirm && handleDelete(deleteConfirm)}
        onCancel={() => setDeleteConfirm(null)}
      />

      <ConfirmDialog
        isOpen={bulkDeleteConfirm}
        title="Delete Secrets"
        message={`Deleting ${selected.length} secret${selected.length === 1 ? '' : 's'} from ${activeEnv} cannot be undone. Every deletion is recorded in the audit log.`}
        type="error"
        confirmLabel="Delete"
        confirmText={`delete ${selected.length}`}
        confirmTextLabel="phrase"
        isBusy={bulkDeleting}
        onConfirm={handleBulkDelete}
        onCancel={() => {
          bulkAttempt.current += 1;
          setBulkDeleteConfirm(false);
        }}
      />

      <ConfirmDialog
        isOpen={deleteEnvConfirm && secretsKnown}
        title="Delete Environment"
        message={`Deleting ${activeEnv} removes the environment and all ${allSecrets.length} secret${allSecrets.length === 1 ? '' : 's'} in it. This cannot be undone.`}
        type="error"
        confirmLabel="Delete Environment"
        confirmText={activeEnv}
        confirmTextLabel="environment name"
        isBusy={deletingEnv}
        onConfirm={handleDeleteEnvironment}
        onCancel={() => {
          deleteEnvAttempt.current += 1;
          setDeletingEnv(false);
          setDeleteEnvConfirm(false);
        }}
      />

      {/* Create/Edit Secret Dialog */}
      <SecretFormDialog
        isOpen={showCreateSecret || !!editSecret}
        secret={editSecret}
        initialName={newKeyName}
        onClose={() => {
          setShowCreateSecret(false);
          setNewKeyName('');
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
                  setNewKeyName('');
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
      {/* Mounted per environment, so a token that arrives late has nowhere to appear */}
      {showTokens && currentEnvId && (
        <ServiceTokensDialog
          key={currentEnvId}
          isOpen
          vaultName={vault.name}
          environmentId={currentEnvId}
          environmentName={activeEnv}
          onClose={() => setShowTokens(false)}
        />
      )}
      <RotateKeyDialog
        vault={vault}
        secretCount={secretTotal}
        isOpen={showRotateKey}
        onClose={closeRotateKey}
      />
    </AppLayout>
  );
};

/** Keyed by vault: a selection, filter or open dialog must never carry over to another vault. */
export const VaultPage = () => {
  const { id = '' } = useParams<{ id: string }>();
  return <VaultView key={id} id={id} />;
};

export default VaultPage;
