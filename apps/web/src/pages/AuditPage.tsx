import { NAV_ITEMS } from '@/lib/navigation';
import { auditApi } from '@/lib/api-client';
import { useDialog } from '@/hooks/use-dialog';
import { DialogTitle } from '@/components/DialogTitle';
import { useState, useSyncExternalStore } from 'react';
import { csvCell } from '@/lib/csv';
import { AppLayout } from '@/components/AppLayout';
import { Panel, Button, Input, Select } from '@/components/win95';
import { EmptyState } from '@/components/EmptyState';
import { LoadingState } from '@/components/LoadingState';
import { ErrorMessage } from '@/components/ErrorMessage';
import { ChevronLeft, ChevronRight, X, Download } from 'lucide-react';
import { AUDIT_ACTIONS } from '@/types/api';
import { isProductionEnvironment } from '@/lib/environments';
import type { AuditEvent, AuditAction } from '@/types/api';
import { useAuditLogs } from '@/hooks/use-audit';
import { useVaults } from '@/hooks/use-vaults';
import { useCurrentOrganization } from '@/contexts/OrganizationContext';
import { useDocumentTitle } from '@/hooks/use-document-title';

const actionOptions: { value: string; label: string }[] = [
  { value: '', label: 'All Actions' },
  ...AUDIT_ACTIONS,
];

/**
 * Converts a YYYY-MM-DD value from a date input into the RFC 3339 instant at local midnight,
 * optionally some days later, so filters follow the viewer's time zone. The API treats
 * endDate as exclusive, so the "To" day is passed as the following midnight.
 */
const localDayStart = (day: string, addDays = 0): string | undefined => {
  if (!day) return undefined;
  const [year, month, date] = day.split('-').map(Number);
  return new Date(year, month - 1, date + addDays).toISOString();
};

const formatTimestamp = (ts: string) => {
  const date = new Date(ts);
  return date.toLocaleString('en-US', {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  });
};

const actionColors: Record<string, string> = {
  'secret.revealed': 'text-warning',
  'secret.deleted': 'text-warning',
  'member.removed': 'text-warning',
  'login.failure': 'text-warning',
  'vault.deleted': 'text-warning',
  'env.deleted': 'text-warning',
  'secret.created': 'text-success',
  'member.added': 'text-success',
  'vault.created': 'text-success',
  'env.created': 'text-success',
  'login.success': 'text-info',
  'audit.gap_accepted': 'text-warning',
  'user.mfa_disabled': 'text-warning',
  'user.mfa_recovery_used': 'text-warning',
  'user.mfa_enabled': 'text-success',
};

const actionIcons: Record<string, string> = {
  'secret.revealed': 'REVEAL',
  'secret.deleted': 'DELETE',
  'secret.created': 'CREATE',
  'secret.updated': 'UPDATE',
  'member.added': 'ADD',
  'member.removed': 'REMOVE',
  'member.role_changed': 'ROLE',
  'vault.created': 'CREATE',
  'vault.updated': 'UPDATE',
  'vault.deleted': 'DELETE',
  'vault.key_rotated': 'ROTATE',
  'env.created': 'CREATE',
  'env.updated': 'UPDATE',
  'env.deleted': 'DELETE',
  'login.success': 'LOGIN',
  'login.failure': 'FAIL',
  'user.password_changed': 'PASSWORD',
  'user.password_reset': 'PASSWORD',
  'user.sessions_revoked': 'SIGN OUT',
  'secret.restored': 'RESTORE',
  'env.imported': 'IMPORT',
  'env.exported': 'EXPORT',
  'token.created': 'TOKEN',
  'token.revoked': 'TOKEN',
  'invite.created': 'INVITE',
  'invite.revoked': 'INVITE',
  'invite.accepted': 'INVITE',
  'org.updated': 'UPDATE',
  'org.member_role_changed': 'ROLE',
  'org.member_removed': 'REMOVE',
  'login.locked': 'LOCKED',
  'audit.gap_accepted': 'ACCEPT',
  'user.mfa_enabled': '2FA ON',
  'user.mfa_disabled': '2FA OFF',
  'user.mfa_recovery_used': 'RECOVERY',
  'user.mfa_recovery_codes_replaced': 'RECOVERY',
};

const AuditIcon = NAV_ITEMS.find((item) => item.path === '/audit')!.icon;
const desktopQuery = '(min-width: 1024px)';
const subscribeToDesktop = (notify: () => void) => {
  const media = window.matchMedia(desktopQuery);
  media.addEventListener('change', notify);
  return () => media.removeEventListener('change', notify);
};
const isDesktop = () => window.matchMedia(desktopQuery).matches;

const EventDetails = ({ event }: { event: AuditEvent }) => (
  <div className="space-y-2 text-win-body">
    <div className="border-b border-border/50 pb-2 last:border-b-0 last:pb-0">
      <div className="text-win-small text-muted-foreground mb-1">Event ID</div>
      <div className="font-mono text-win-small break-all">{event.id}</div>
    </div>

    <div className="border-b border-border/50 pb-2 last:border-b-0 last:pb-0">
      <div className="text-win-small text-muted-foreground mb-1">Timestamp</div>
      <div>{formatTimestamp(event.timestamp)}</div>
    </div>

    <div className="border-b border-border/50 pb-2 last:border-b-0 last:pb-0">
      <div className="text-win-small text-muted-foreground mb-1">Action</div>
      <div className={`font-semibold ${actionColors[event.action] || ''}`}>{event.action}</div>
    </div>

    <div className="border-b border-border/50 pb-2 last:border-b-0 last:pb-0">
      <div className="text-win-small text-muted-foreground mb-1">User</div>
      <div>{event.userEmail}</div>
      <div className="text-win-small text-muted-foreground font-mono">{event.userId}</div>
    </div>

    <div className="border-b border-border/50 pb-2 last:border-b-0 last:pb-0">
      <div className="text-win-small text-muted-foreground mb-1">Target</div>
      <div className="font-mono">{event.targetName || 'No target'}</div>
      {event.targetId && (
        <div className="text-win-small text-muted-foreground font-mono">{event.targetId}</div>
      )}
    </div>

    <div className="border-b border-border/50 pb-2 last:border-b-0 last:pb-0">
      <div className="text-win-small text-muted-foreground mb-1">Location</div>
      <div>
        {event.vaultName || 'No vault'}
        {event.environmentName && (
          <span className={isProductionEnvironment(event.environmentName) ? 'text-warning' : ''}>
            {' / '}
            {event.environmentName}
          </span>
        )}
      </div>
    </div>

    <div className="border-b border-border/50 pb-2 last:border-b-0 last:pb-0">
      <div className="text-win-small text-muted-foreground mb-1">IP Address</div>
      <div className="font-mono">{event.ipAddress || 'Unknown'}</div>
    </div>

    <div className="border-b border-border/50 pb-2 last:border-b-0 last:pb-0">
      <div className="text-win-small text-muted-foreground mb-1">User Agent</div>
      <div className="text-win-small break-all">
        {event.userAgent
          ? event.userAgent.length > 100
            ? `${event.userAgent.slice(0, 100)}…`
            : event.userAgent
          : 'Unknown'}
      </div>
    </div>

    {Object.keys(event.metadata).length > 0 && (
      <div className="border-b border-border/50 pb-2 last:border-b-0 last:pb-0">
        <div className="text-win-small text-muted-foreground mb-1">Metadata</div>
        <pre
          className="font-mono text-win-small overflow-auto max-h-[80px] bg-input p-1"
          tabIndex={0}
          role="region"
          aria-label="Event metadata"
        >
          {JSON.stringify(event.metadata, null, 2)}
        </pre>
      </div>
    )}
  </div>
);

export const AuditPage = () => {
  useDocumentTitle('Audit Log');
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [exportProgress, setExportProgress] = useState<{ count: number; total: number } | null>(
    null,
  );
  const [exportError, setExportError] = useState(false);
  const desktop = useSyncExternalStore(subscribeToDesktop, isDesktop);
  const [currentPage, setCurrentPage] = useState(1);
  const [filters, setFilters] = useState({
    vault: '',
    action: '',
    user: '',
    startDate: '',
    endDate: '',
  });

  const pageSize = 25;

  // Fetch vaults for filter dropdown
  const { currentOrganization } = useCurrentOrganization();
  const { data: vaults } = useVaults(currentOrganization?.id);

  // Build API filters from UI state
  const apiFilters = {
    organizationId: currentOrganization?.id,
    vaultId: filters.vault || undefined,
    action: (filters.action as AuditAction) || undefined,
    userEmail: filters.user || undefined,
    startDate: localDayStart(filters.startDate),
    endDate: localDayStart(filters.endDate, 1),
    page: currentPage,
    limit: pageSize,
  };

  // Fetch audit logs
  const { data, isLoading, error, refetch, isFetching } = useAuditLogs(apiFilters);

  const events = data?.data ?? [];
  const selectedEvent = events.find((event) => event.id === selectedId);
  const clearSelection = () => setSelectedId(null);
  const dialogOpen = !desktop && !!selectedEvent;
  const dialogRef = useDialog<HTMLDivElement>(dialogOpen, clearSelection);
  const total = data?.total || 0;
  const totalPages = Math.ceil(total / pageSize);

  const changePage = (page: number) => {
    clearSelection();
    setCurrentPage(page);
  };

  const changeFilters = (next: typeof filters) => {
    setFilters(next);
    changePage(1);
  };

  const clearFilters = () => {
    changeFilters({
      vault: '',
      action: '',
      user: '',
      startDate: '',
      endDate: '',
    });
  };

  const hasActiveFilters = Object.values(filters).some((v) => v !== '');

  const exportToCSV = async () => {
    setExportError(false);
    setExportProgress({ count: 0, total });
    const exportedEvents: AuditEvent[] = [];
    // The API caps pages at 200. Fetch 50 at a time to show export progress.
    const exportLimit = 50;
    // Events keep arriving, so the export stops at the moment it was asked for
    const now = new Date().toISOString();
    const endDate = apiFilters.endDate && apiFilters.endDate < now ? apiFilters.endDate : now;
    try {
      let page = 1;
      let expectedTotal: number;
      do {
        const result = await auditApi.list({ ...apiFilters, endDate, page, limit: exportLimit });
        if (page === 1) expectedTotal = result.total;
        if (
          result.total !== expectedTotal ||
          result.data.length !== Math.min(exportLimit, expectedTotal - exportedEvents.length)
        ) {
          throw new Error('Audit results changed during export');
        }
        exportedEvents.push(...result.data);
        setExportProgress({ count: exportedEvents.length, total: expectedTotal });
        page += 1;
      } while (exportedEvents.length < expectedTotal);

      if (new Set(exportedEvents.map((event) => event.id)).size !== expectedTotal) {
        throw new Error('Audit results changed during export');
      }
      const headers = [
        'Timestamp',
        'Action',
        'User',
        'Vault',
        'Environment',
        'Target',
        'IP Address',
      ];
      const rows = exportedEvents.map((e) => [
        formatTimestamp(e.timestamp),
        e.action,
        e.userEmail,
        e.vaultName || '',
        e.environmentName || '',
        e.targetName || '',
        e.ipAddress || '',
      ]);

      const csvContent = [
        headers.join(','),
        ...rows.map((row) => row.map((cell) => `"${csvCell(cell)}"`).join(',')),
      ].join('\n');

      const blob = new Blob([csvContent], { type: 'text/csv' });
      const url = window.URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `audit-log-${new Date().toISOString().split('T')[0]}.csv`;
      a.click();
      window.URL.revokeObjectURL(url);
    } catch {
      setExportError(true);
    } finally {
      setExportProgress(null);
    }
  };

  // Build vault options from fetched data
  const vaultOptions: { value: string; label: string }[] = [
    { value: '', label: 'All Vaults' },
    ...(vaults?.map((v) => ({ value: v.id, label: v.name })) || []),
  ];

  return (
    <AppLayout
      title="Audit Log"
      icon={AuditIcon}
      description="Who revealed, changed or exported what, and when"
      actions={
        <>
          {hasActiveFilters && (
            <Button onClick={clearFilters} className="!min-w-0 flex items-center gap-1">
              <X size={12} />
              Clear Filters
            </Button>
          )}
          <Button
            onClick={exportToCSV}
            className="flex items-center gap-1"
            disabled={total === 0 || isLoading || !!exportProgress}
          >
            <Download size={12} strokeWidth={1.5} />
            {exportProgress
              ? `Exporting ${exportProgress.count} of ${exportProgress.total}...`
              : 'Export CSV'}
          </Button>
        </>
      }
    >
      <div className="space-y-win-sm h-full flex flex-col">
        {exportError && (
          <p role="alert" className="win-border-groove p-2 text-warning">
            Could not export the audit log. Try Export CSV again.
          </p>
        )}
        <div className="grid grid-cols-1 lg:grid-cols-3 gap-win-sm flex-1 min-h-0">
          {/* Main Panel: twice the inspector, because the list drives it */}
          <div className="lg:col-span-2 min-w-0 flex flex-col">
            {/* Filters */}
            <Panel className="mb-win-sm">
              <div className="grid grid-cols-6 xl:grid-cols-5 gap-2">
                <div className="col-span-3 sm:col-span-2 xl:col-span-1 min-w-0">
                  <label htmlFor="audit-vault" className="block text-win-body mb-1">
                    Vault:
                  </label>
                  <Select
                    id="audit-vault"
                    value={filters.vault}
                    onChange={(e) => changeFilters({ ...filters, vault: e.target.value })}
                    options={vaultOptions}
                    className="w-full"
                  />
                </div>
                <div className="col-span-3 sm:col-span-2 xl:col-span-1 min-w-0">
                  <label htmlFor="audit-action" className="block text-win-body mb-1">
                    Action:
                  </label>
                  <Select
                    id="audit-action"
                    value={filters.action}
                    onChange={(e) => changeFilters({ ...filters, action: e.target.value })}
                    options={actionOptions}
                    className="w-full"
                  />
                </div>
                <div className="col-span-6 sm:col-span-2 xl:col-span-1 min-w-0">
                  <label htmlFor="audit-user" className="block text-win-body mb-1">
                    User:
                  </label>
                  <Input
                    id="audit-user"
                    value={filters.user}
                    onChange={(e) => changeFilters({ ...filters, user: e.target.value })}
                    placeholder="Filter by email"
                    className="w-full"
                  />
                </div>
                <div className="col-span-3 sm:col-span-3 xl:col-span-1 min-w-0">
                  <label htmlFor="audit-from" className="block text-win-body mb-1">
                    From:
                  </label>
                  <Input
                    id="audit-from"
                    type="date"
                    value={filters.startDate}
                    onChange={(e) => changeFilters({ ...filters, startDate: e.target.value })}
                    className="w-full"
                  />
                </div>
                <div className="col-span-3 sm:col-span-3 xl:col-span-1 min-w-0">
                  <label htmlFor="audit-to" className="block text-win-body mb-1">
                    To:
                  </label>
                  <Input
                    id="audit-to"
                    type="date"
                    value={filters.endDate}
                    onChange={(e) => changeFilters({ ...filters, endDate: e.target.value })}
                    className="w-full"
                  />
                </div>
              </div>
            </Panel>

            {/* Events Table */}
            {error ? (
              <ErrorMessage
                error={error}
                action="load the audit log"
                onRetry={() => refetch()}
                isRetrying={isFetching}
              />
            ) : isLoading ? (
              <LoadingState type="table" rows={8} columns={6} />
            ) : events.length === 0 ? (
              <EmptyState
                type="audit"
                message={hasActiveFilters ? undefined : 'No activity has been recorded.'}
              />
            ) : (
              <div className="flex-1 win-border-sunken bg-input overflow-auto">
                <table className="w-full md:min-w-[720px] text-win-body">
                  <thead className="sticky top-0 z-10">
                    <tr className="bg-secondary border-b border-border">
                      <th className="text-left px-2 py-1 font-semibold w-[104px] lg:w-[160px]">
                        Timestamp
                      </th>
                      <th className="text-left px-2 py-1 font-semibold w-[72px] lg:w-[90px]">
                        Action
                      </th>
                      <th className="text-left px-2 py-1 font-semibold">Target</th>
                      <th className="hidden md:table-cell text-left px-2 py-1 font-semibold w-[160px]">
                        User
                      </th>
                      <th className="hidden md:table-cell text-left px-2 py-1 font-semibold w-[120px]">
                        Vault
                      </th>
                      <th className="hidden md:table-cell text-left px-2 py-1 font-semibold w-[90px]">
                        Env
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {events.map((event, idx) => (
                      <tr
                        key={event.id}
                        onClick={(e) => {
                          e.currentTarget.querySelector('button')?.focus();
                          setSelectedId(event.id);
                        }}
                        className={`border-b border-border/50 cursor-pointer ${
                          selectedEvent?.id === event.id
                            ? 'bg-primary text-primary-foreground'
                            : idx % 2 === 1
                              ? 'bg-secondary/40 hover:bg-primary/10'
                              : 'hover:bg-primary/10'
                        }`}
                      >
                        <td className="px-2 py-1 text-win-small font-mono">
                          {formatTimestamp(event.timestamp)}
                        </td>
                        <td
                          className={`px-2 py-1 ${
                            selectedEvent?.id === event.id ? '' : actionColors[event.action] || ''
                          }`}
                        >
                          <span className="font-semibold text-win-small">
                            {actionIcons[event.action] || 'ACTION'}
                          </span>
                          <div className="text-win-small">{event.action.split('.')[0]}</div>
                        </td>
                        <td className="px-2 py-1 font-mono">
                          <button
                            type="button"
                            className="underline text-left break-all min-h-[24px] focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2"
                            aria-label={`${event.action}, ${event.targetName || 'No target'}, ${formatTimestamp(event.timestamp)}`}
                            aria-pressed={selectedEvent?.id === event.id}
                            onKeyDown={(e) => {
                              if (e.key !== 'ArrowUp' && e.key !== 'ArrowDown') return;
                              e.preventDefault();
                              const row = e.currentTarget.closest('tr');
                              const next =
                                e.key === 'ArrowUp'
                                  ? row?.previousElementSibling
                                  : row?.nextElementSibling;
                              next?.querySelector('button')?.focus();
                            }}
                          >
                            {event.targetName || 'No target'}
                          </button>
                        </td>
                        <td className="hidden md:table-cell px-2 py-1 break-all">
                          {event.userEmail}
                        </td>
                        <td className="hidden md:table-cell px-2 py-1">
                          {event.vaultName || 'No vault'}
                        </td>
                        <td
                          className={`hidden md:table-cell px-2 py-1 ${
                            isProductionEnvironment(event.environmentName) &&
                            selectedEvent?.id !== event.id
                              ? 'text-warning font-semibold'
                              : ''
                          }`}
                        >
                          {event.environmentName || 'No environment'}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}

            {/* Pagination */}
            <div className="win-border-raised bg-background p-1 flex items-center justify-between mt-1">
              <span className="text-win-small text-muted-foreground">
                Showing {total > 0 ? (currentPage - 1) * pageSize + 1 : 0}-
                {Math.min(currentPage * pageSize, total)} of {total} events
              </span>
              <div className="flex gap-1 items-center">
                <Button
                  className="!min-w-0 !px-2"
                  disabled={currentPage === 1 || isLoading}
                  onClick={() => changePage(currentPage - 1)}
                  aria-label="Previous page"
                >
                  <ChevronLeft size={12} />
                </Button>
                <span className="text-win-body px-2">
                  Page {currentPage} of {totalPages || 1}
                </span>
                <Button
                  className="!min-w-0 !px-2"
                  disabled={currentPage >= totalPages || isLoading}
                  onClick={() => changePage(currentPage + 1)}
                  aria-label="Next page"
                >
                  <ChevronRight size={12} />
                </Button>
              </div>
            </div>
          </div>

          {/* Detail Panel */}
          {desktop && (
            <div className="min-w-0">
              <Panel className="h-full">
                <div className="flex items-center gap-2 mb-2">
                  <AuditIcon size={14} strokeWidth={1.5} aria-hidden="true" />
                  <h2 className="text-win-section font-semibold">Event Details</h2>
                </div>

                {selectedEvent ? (
                  <EventDetails event={selectedEvent} />
                ) : (
                  <div className="text-muted-foreground text-win-body py-4 text-center">
                    Select an event to view details.
                  </div>
                )}
              </Panel>
            </div>
          )}
        </div>
      </div>
      {dialogOpen && selectedEvent && (
        <div className="fixed inset-0 z-50 flex items-center justify-center p-4 lg:hidden">
          <div className="absolute inset-0 bg-foreground/20" onClick={clearSelection} />
          <div
            ref={dialogRef}
            role="dialog"
            aria-modal="true"
            aria-labelledby="audit-event-title"
            className="relative z-10 win-border-raised bg-background w-full max-w-[480px] max-h-[90vh] overflow-auto"
          >
            <DialogTitle
              id="audit-event-title"
              icon={AuditIcon}
              title="Event Details"
              onClose={clearSelection}
            />
            <div className="p-3 space-y-2">
              <EventDetails event={selectedEvent} />
              <div className="flex justify-end pt-2 border-t border-border">
                <Button onClick={clearSelection}>Close</Button>
              </div>
            </div>
          </div>
        </div>
      )}
    </AppLayout>
  );
};

export default AuditPage;
