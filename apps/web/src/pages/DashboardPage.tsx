import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useCurrentOrganization } from '@/contexts/OrganizationContext';
import { TeamRoute } from '@/components/ProtectedRoute';
import { canCreateVaults } from '@/lib/organizations';
import { Panel, Button } from '@/components/win95';
import { VaultFormDialog } from '@/components/VaultFormDialog';
import { HealthMap } from '@/components/health/HealthMap';
import { AppLayout } from '@/components/AppLayout';
import { RoleBadge } from '@/components/RoleBadge';
import { useVaults, useCreateVault } from '@/hooks/use-vaults';
import { useAuditLogs } from '@/hooks/use-audit';
import {
  useDashboardAlerts,
  useDashboardStats,
  useHealth,
  useHealthMap,
} from '@/hooks/use-dashboard';
import { formatUptime } from '@/lib/format';
import { compareUrgency, describeHealth, needsAttention, secretPath } from '@/lib/health-map';
import { LoadingState } from '@/components/LoadingState';
import { ErrorMessage } from '@/components/ErrorMessage';
import {
  Database,
  AlertTriangle,
  Activity,
  Home,
  ChevronRight,
  Server,
  Key,
  RefreshCw,
  Users,
  Check,
} from 'lucide-react';
import { AUDIT_ACTIONS } from '@/types/api';
import type {
  DashboardAlert,
  DashboardAlertType,
  HealthState,
  VaultCreateRequest,
  VaultRole,
} from '@/types/api';
import { isProductionEnvironment } from '@/lib/environments';
import { useDocumentTitle } from '@/hooks/use-document-title';
import { DEMO_MODE } from '@/lib/site';

const actionLabels = new Map<string, string>(AUDIT_ACTIONS.map((a) => [a.value, a.label]));

const MAX_ATTENTION = 50;
/** What the API sends at most */
const MAX_ALERTS = 50;

interface AttentionItem {
  id: string;
  to: string;
  title: string;
  where: string;
  status: string;
  /** Absent for a person rather than a secret */
  state?: HealthState;
}

const ALERT_STATES: Partial<Record<DashboardAlertType, HealthState>> = {
  secret_expired: 'expired',
  secret_expiring: 'soon',
  rotation_overdue: 'overdue',
};

/** Most urgent first; people are not in it */
const ALERT_ORDER: DashboardAlertType[] = ['secret_expired', 'rotation_overdue', 'secret_expiring'];

const fromAlert = (alert: DashboardAlert): AttentionItem => {
  const state = ALERT_STATES[alert.type];
  const query = new URLSearchParams({ env: alert.environmentName ?? '', q: alert.targetName });
  return {
    id: `${alert.type}-${alert.targetId}-${alert.vaultId}`,
    to: state ? `/vaults/${alert.vaultId}?${query}` : `/vaults/${alert.vaultId}/access`,
    title: state ? alert.targetName : alert.message,
    where: alert.environmentName
      ? `${alert.vaultName} / ${alert.environmentName}`
      : alert.vaultName,
    status: state && alert.dueAt ? new Date(alert.dueAt).toLocaleDateString() : '',
    state,
  };
};

const count = (n: number, one: string, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;

const activityIcons: Record<string, typeof AlertTriangle> = {
  'secret.revealed': Key,
  'secret.updated': RefreshCw,
  'secret.created': Key,
  'secret.deleted': Key,
  'member.added': Users,
  'member.removed': Users,
  'member.role_changed': Users,
  'vault.created': Database,
  'vault.updated': Database,
  'vault.deleted': Database,
  'vault.key_rotated': Database,
  'env.created': Server,
  'env.updated': Server,
  'env.deleted': Server,
};

// Helper function to format relative time
function formatRelativeTime(timestamp: string): string {
  const diff = Date.now() - new Date(timestamp).getTime();
  const minutes = Math.floor(diff / 60000);
  if (minutes < 60) return `${minutes} min ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h ago`;
  return `${Math.floor(hours / 24)}d ago`;
}

export const DashboardPage = () => (
  <TeamRoute title="Dashboard" icon={Home}>
    <DashboardContent />
  </TeamRoute>
);

const DashboardContent = () => {
  useDocumentTitle('Dashboard');
  const [showCreateVault, setShowCreateVault] = useState(false);

  // Fetch real data
  const { currentOrganization } = useCurrentOrganization();
  const orgId = currentOrganization?.id;
  const {
    data: vaults = [],
    isLoading: vaultsLoading,
    error: vaultsError,
    refetch: refetchVaults,
    isFetching: refetchingVaults,
  } = useVaults(orgId);
  // Recent changes and reveals; logins would crowd everything else out
  const { data: auditData, isLoading: auditLoading } = useAuditLogs({
    limit: 5,
    page: 1,
    excludeAction: ['login.success', 'login.failure', 'user.session_refreshed'],
    organizationId: orgId,
  });
  const {
    data: stats,
    isLoading: statsLoading,
    error: statsError,
    refetch: refetchStats,
    isFetching: refetchingStats,
  } = useDashboardStats(orgId);
  const { data: health, isError: healthError } = useHealth();
  const {
    data: alerts = [],
    isError: alertsError,
    isPending: alertsPending,
  } = useDashboardAlerts(orgId);
  const { data: healthMap, isError: healthMapFailed, isPending: mapPending } = useHealthMap(orgId);
  const createVaultMutation = useCreateVault();
  const apiHealthy = !healthError && health?.status === 'ok';

  // Transform audit events to activity format
  const recentActivity = (auditData?.data || []).map((event) => ({
    id: event.id,
    type: event.action,
    label: actionLabels.get(event.action) ?? event.action,
    target: event.targetName,
    user: event.userEmail,
    vault: event.vaultName,
    env: event.environmentName,
    timestamp: formatRelativeTime(event.timestamp),
  }));

  // Use first 5 vaults for display
  const displayVaults = vaults.slice(0, 5);

  // One definition of "needs attention": the map's. The alerts look further ahead, so they only
  // add what the map cannot know: people, secrets past the length the API cuts it to, or
  // everything when the API is older than this page
  // A map that could not be refreshed may be missing the newest trouble
  const freshMap = healthMapFailed ? null : healthMap;
  const mapComplete = !!freshMap && freshMap.secrets.length >= freshMap.total;
  const mapped = new Set(freshMap?.secrets.map((secret) => secret.secretId));
  const secretAlerts = new Map<string, DashboardAlert>();
  if (!mapComplete) {
    for (const alert of alerts) {
      if (!ALERT_ORDER.includes(alert.type) || mapped.has(alert.targetId)) continue;
      const known = secretAlerts.get(alert.targetId);
      // One secret can be both expired and overdue; it is still one thing to do
      if (!known || ALERT_ORDER.indexOf(alert.type) < ALERT_ORDER.indexOf(known.type)) {
        secretAlerts.set(alert.targetId, alert);
      }
    }
  }
  const inMap: AttentionItem[] = (freshMap?.secrets ?? []).filter(needsAttention).map((secret) => ({
    id: secret.secretId,
    to: secretPath(secret),
    title: secret.keyName,
    where: `${secret.vaultName} / ${secret.environmentName}`,
    status: describeHealth(secret),
    state: secret.state,
  }));
  const attention: AttentionItem[] = [
    ...[...[...secretAlerts.values()].map(fromAlert), ...inMap].sort(
      (a, b) =>
        compareUrgency({ state: a.state ?? 'none' }, { state: b.state ?? 'none' }) ||
        a.title.localeCompare(b.title),
    ),
    ...alerts.filter((alert) => alert.type === 'member_inactive').map(fromAlert),
  ];
  // The API stops at MAX_ALERTS, and its alerts leave out rotations that are only coming up
  const mayBeMore = !mapComplete || alertsError || alerts.length >= MAX_ALERTS;
  const checking = mapPending || alertsPending;
  const attentionText = checking
    ? 'Checking for attention'
    : attention.length > 0
      ? `${mayBeMore ? 'At least ' : ''}${attention.length} ${attention.length === 1 ? 'needs' : 'need'} attention`
      : !mayBeMore
        ? 'Nothing needs attention'
        : alertsError
          ? 'Attention unknown'
          : 'No alerts';

  // Loading state
  if (vaultsLoading || auditLoading || statsLoading) {
    return (
      <AppLayout title="Dashboard" icon={Home}>
        <LoadingState type="page" message="Loading dashboard..." />
      </AppLayout>
    );
  }

  // Error state
  if (vaultsError || statsError || !stats) {
    return (
      <AppLayout title="Dashboard" icon={Home}>
        <ErrorMessage
          error={vaultsError || statsError || new Error('Failed to load dashboard')}
          action="load the dashboard"
          onRetry={() => {
            refetchVaults();
            refetchStats();
          }}
          isRetrying={refetchingVaults || refetchingStats}
        />
      </AppLayout>
    );
  }

  return (
    <AppLayout
      title="Dashboard"
      icon={Home}
      status={[
        count(stats.secrets, 'secret'),
        count(stats.vaults, 'vault'),
        count(stats.environments, 'environment'),
        <span
          key="attention"
          className={!checking && attention.length > 0 ? 'font-semibold text-warning' : ''}
        >
          {attentionText}
        </span>,
        <span key="people" title={`Logged in within ${stats.activeWindowDays} days`}>
          {stats.activeUsers} of {count(stats.users, 'person', 'people')} active
        </span>,
        <span key="api" className={apiHealthy ? '' : 'font-semibold text-warning'}>
          {apiHealthy ? 'Server running' : health ? 'Server has a problem' : 'Server unreachable'}
        </span>,
      ]}
    >
      <div className="space-y-win-sm">
        {/* Absent when the API is older than this page */}
        {freshMap && <HealthMap data={freshMap} />}
        {healthMapFailed && (
          <Panel>
            <p role="alert" className="text-win-body text-warning">
              Secret health could not be loaded. Reload the page to try again.
            </p>
          </Panel>
        )}

        {/* Two equal columns; each pair of panels shares its row's height */}
        <div className="grid grid-cols-1 lg:grid-cols-2 gap-win-sm">
          {/* Vaults Panel */}
          <Panel className="min-w-0">
            <div className="flex items-center justify-between mb-2 min-h-[28px]">
              <div className="flex items-center gap-2">
                <Database size={14} strokeWidth={1.5} />
                <h2 className="text-win-section font-semibold">Vaults</h2>
              </div>
              {canCreateVaults(currentOrganization?.role) && (
                <Button
                  className="!min-w-0 !px-2 !py-1 text-win-small"
                  onClick={() => setShowCreateVault(true)}
                >
                  New Vault
                </Button>
              )}
            </div>

            <div className="relative win-border-sunken bg-input overflow-x-auto">
              <table className="w-full text-win-body">
                <thead>
                  <tr className="bg-secondary border-b border-border">
                    <th className="text-left px-2 py-1 font-semibold">Name</th>
                    <th className="text-left px-2 py-1 font-semibold">Organization</th>
                    <th className="text-left px-2 py-1 font-semibold w-[100px]">Role</th>
                    <th className="text-left px-2 py-1 font-semibold w-[70px]">Secrets</th>
                    <th className="w-[40px]"></th>
                  </tr>
                </thead>
                <tbody>
                  {displayVaults.map((vault, idx) => (
                    <tr
                      key={vault.id}
                      className={`border-b border-border/50 hover:bg-primary/10 ${
                        idx % 2 === 1 ? 'bg-secondary/40' : ''
                      }`}
                    >
                      <td className="px-2 py-1">
                        <Link
                          to={`/vaults/${vault.id}`}
                          className="hover:underline text-info font-semibold"
                        >
                          {vault.name}
                        </Link>
                      </td>
                      <td className="px-2 py-1">{vault.organizationName}</td>
                      <td className="px-2 py-1">
                        <RoleBadge role={vault.userRole} size="sm" />
                      </td>
                      <td className="px-2 py-1 text-center">{vault.secretCount || 0}</td>
                      <td className="px-2 py-1">
                        {/* Repeats the name's link for pointer users only */}
                        <Link to={`/vaults/${vault.id}`} tabIndex={-1} aria-hidden="true">
                          <ChevronRight size={14} strokeWidth={1.5} />
                        </Link>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>

            <div className="mt-2">
              <Link to="/vaults" className="text-win-small text-info hover:underline">
                View all vaults
              </Link>
            </div>
          </Panel>

          {/* Alerts Panel */}
          <Panel>
            <div className="flex items-center gap-2 mb-2 min-h-[28px]">
              <AlertTriangle size={14} strokeWidth={1.5} className="text-warning" />
              <h2 className="text-win-section font-semibold">Needs attention</h2>
              <span className="ml-auto text-muted-foreground">
                {checking
                  ? ''
                  : !mayBeMore
                    ? attention.length
                    : attention.length > 0
                      ? `at least ${attention.length}`
                      : 'unknown'}
              </span>
            </div>

            <div className="win-border-sunken bg-input max-h-[180px] overflow-auto">
              {attention.slice(0, MAX_ATTENTION).map((item) => (
                <Link
                  key={item.id}
                  to={item.to}
                  className="flex min-h-[38px] items-center gap-2 border-b border-border/50 px-2 py-1 hover:bg-primary/10"
                >
                  {item.state ? (
                    <span className="health-swatch" data-state={item.state} aria-hidden="true" />
                  ) : (
                    <Users size={14} strokeWidth={1.5} className="shrink-0" aria-hidden="true" />
                  )}
                  <span className="min-w-0 flex-1">
                    <span className="block truncate font-semibold">{item.title}</span>
                    <span className="block truncate text-muted-foreground">{item.where}</span>
                  </span>
                  <span className="shrink-0">{item.status}</span>
                </Link>
              ))}
              {attention.length > MAX_ATTENTION && (
                <p className="px-2 py-1 text-center text-muted-foreground">
                  The {MAX_ATTENTION} most urgent
                  {!checking && ` of ${mayBeMore ? 'at least ' : ''}${attention.length}`}.
                </p>
              )}
              {alertsError && (
                <div className="px-2 py-4 text-center text-warning">Could not load the alerts.</div>
              )}
              {!alertsError && !checking && attention.length === 0 && (
                <div className="px-2 py-4 text-center text-muted-foreground">
                  {mapComplete ? (
                    <>
                      <Check size={16} className="mx-auto mb-1 text-success" />
                      Nothing is expired, overdue or due soon.
                    </>
                  ) : (
                    'No alerts. Rotations that are only coming up are not checked here.'
                  )}
                </div>
              )}
            </div>
          </Panel>

          {/* Recent Activity Panel */}
          <Panel>
            <div className="flex items-center gap-2 mb-2 min-h-[28px]">
              <Activity size={14} strokeWidth={1.5} />
              <h2 className="text-win-section font-semibold">Recent activity</h2>
            </div>

            <div
              className="win-border-sunken bg-input max-h-[180px] overflow-auto"
              tabIndex={0}
              role="region"
              aria-label="Recent activity"
            >
              {recentActivity.map((activity) => {
                const Icon = activityIcons[activity.type] || Activity;
                return (
                  <div
                    key={activity.id}
                    className="px-2 py-1 border-b border-border/50 text-win-body"
                  >
                    <div className="flex items-center gap-2">
                      <Icon size={10} strokeWidth={1.5} className="flex-shrink-0" />
                      <span className="font-semibold truncate min-w-0">
                        {activity.label}
                        {activity.target && (
                          <span className="font-normal font-mono"> {activity.target}</span>
                        )}
                      </span>
                      <span className="text-muted-foreground text-win-small ml-auto whitespace-nowrap">
                        {activity.timestamp}
                      </span>
                    </div>
                    <div className="text-win-small text-muted-foreground pl-4">
                      {activity.user}
                      {activity.vault && ` in ${activity.vault}`}
                      {activity.vault && activity.env && (
                        <span
                          className={isProductionEnvironment(activity.env) ? 'text-warning' : ''}
                        >
                          /{activity.env}
                        </span>
                      )}
                    </div>
                  </div>
                );
              })}
              {recentActivity.length === 0 && (
                <div className="px-2 py-4 text-center text-muted-foreground text-win-body">
                  No recent activity
                </div>
              )}
            </div>

            <div className="mt-2">
              <Link to="/audit" className="text-win-small text-info hover:underline">
                View full audit log
              </Link>
            </div>
          </Panel>

          {/* System Status Panel */}
          <Panel>
            <div className="flex items-center gap-2 mb-2 min-h-[28px]">
              <Server size={14} strokeWidth={1.5} />
              <h2 className="text-win-section font-semibold">Server</h2>
            </div>

            <div className="space-y-1 text-win-body">
              <div className="flex justify-between items-center">
                <span>API:</span>
                {apiHealthy ? (
                  <span className="text-success font-semibold flex items-center gap-1">
                    <span className="w-2 h-2 rounded-full bg-success" />
                    Running
                  </span>
                ) : (
                  <span className="text-warning font-semibold flex items-center gap-1">
                    <span className="w-2 h-2 rounded-full bg-warning" />
                    {health ? 'Has a problem' : 'Unreachable'}
                  </span>
                )}
              </div>
              <div className="flex justify-between">
                <span>Database:</span>
                <span className="font-semibold">{health?.database ?? 'unknown'}</span>
              </div>
              <div className="flex justify-between">
                <span>Encryption:</span>
                <span className="font-semibold">
                  {DEMO_MODE ? 'none in the demo' : 'AES-256-GCM envelope'}
                </span>
              </div>
              <div className="flex justify-between">
                <span>Schema Version:</span>
                <span className="text-muted-foreground">
                  {health?.migrationVersion ?? 'unknown'}
                </span>
              </div>
              <div className="flex justify-between">
                <span>API Uptime:</span>
                <span className="text-muted-foreground">
                  {health ? formatUptime(health.uptimeSeconds) : 'unknown'}
                </span>
              </div>
              <div className="flex justify-between">
                <span>API Version:</span>
                <span className="text-muted-foreground">{health?.version ?? 'unknown'}</span>
              </div>
            </div>
          </Panel>
        </div>
      </div>

      {/* Create Vault Dialog */}
      <VaultFormDialog
        isOpen={showCreateVault}
        onClose={() => setShowCreateVault(false)}
        onSave={async (data) => {
          await createVaultMutation.mutateAsync({
            ...(data as VaultCreateRequest),
            organizationId: orgId,
          });
          setShowCreateVault(false);
        }}
      />
    </AppLayout>
  );
};

export default DashboardPage;
