import { useState, useCallback, useMemo } from 'react';
import { csvCell } from '@/lib/csv';
import { AppLayout } from '@/components/AppLayout';
import { Panel, Button, Input, Select } from '@/components/win95';
import { EmptyState } from '@/components/EmptyState';
import { LoadingState } from '@/components/LoadingState';
import { ErrorMessage } from '@/components/ErrorMessage';
import { ChevronLeft, ChevronRight, X, Download, FileText } from 'lucide-react';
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
};

export const AuditPage = () => {
  useDocumentTitle('Audit Log');
  const [selectedEvent, setSelectedEvent] = useState<AuditEvent | null>(null);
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

  const events = useMemo(() => data?.data ?? [], [data]);
  const total = data?.total || 0;
  const totalPages = Math.ceil(total / pageSize);

  const clearFilters = () => {
    setFilters({
      vault: '',
      action: '',
      user: '',
      startDate: '',
      endDate: '',
    });
    setCurrentPage(1);
  };

  const hasActiveFilters = Object.values(filters).some((v) => v !== '');

  const exportToCSV = useCallback(() => {
    const headers = ['Timestamp', 'Action', 'User', 'Vault', 'Environment', 'Target', 'IP Address'];
    const rows = events.map((e) => [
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
  }, [events]);

  // Build vault options from fetched data
  const vaultOptions: { value: string; label: string }[] = [
    { value: '', label: 'All Vaults' },
    ...(vaults?.map((v) => ({ value: v.id, label: v.name })) || []),
  ];

  return (
    <AppLayout>
      <div className="space-y-win-sm h-full flex flex-col">
        {/* Page Header */}
        <div className="win-border-raised bg-background p-2 flex items-center justify-between">
          <div>
            <h1 className="text-win-title font-semibold">Audit Log</h1>
            <p className="text-win-body text-muted-foreground">
              Who revealed, changed or exported what, and when
            </p>
          </div>
          <div className="flex flex-wrap justify-end gap-1">
            {hasActiveFilters && (
              <Button onClick={clearFilters} className="!min-w-0 flex items-center gap-1">
                <X size={12} />
                Clear Filters
              </Button>
            )}
            <Button
              onClick={exportToCSV}
              className="flex items-center gap-1"
              disabled={events.length === 0 || isLoading}
            >
              <Download size={12} strokeWidth={1.5} />
              Export CSV
            </Button>
          </div>
        </div>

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
                    onChange={(e) => setFilters({ ...filters, vault: e.target.value })}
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
                    onChange={(e) => setFilters({ ...filters, action: e.target.value })}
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
                    onChange={(e) => setFilters({ ...filters, user: e.target.value })}
                    placeholder="Search user..."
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
                    onChange={(e) => setFilters({ ...filters, startDate: e.target.value })}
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
                    onChange={(e) => setFilters({ ...filters, endDate: e.target.value })}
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
              <EmptyState type="audit" />
            ) : (
              <div className="flex-1 win-border-sunken bg-input overflow-auto">
                <table className="w-full min-w-[720px] text-win-body">
                  <thead className="sticky top-0 z-10">
                    <tr className="bg-secondary border-b border-border">
                      <th className="text-left px-2 py-1 font-semibold w-[160px]">Timestamp</th>
                      <th className="text-left px-2 py-1 font-semibold w-[120px]">Action</th>
                      <th className="text-left px-2 py-1 font-semibold">Target</th>
                      <th className="text-left px-2 py-1 font-semibold w-[160px]">User</th>
                      <th className="text-left px-2 py-1 font-semibold w-[120px]">Vault</th>
                      <th className="text-left px-2 py-1 font-semibold w-[80px]">Env</th>
                    </tr>
                  </thead>
                  <tbody>
                    {events.map((event, idx) => (
                      <tr
                        key={event.id}
                        onClick={() => setSelectedEvent(event)}
                        className={`border-b border-border/50 cursor-pointer ${
                          selectedEvent?.id === event.id
                            ? 'bg-primary text-primary-foreground'
                            : idx % 2 === 1
                              ? 'bg-background hover:bg-primary/10'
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
                        <td className="px-2 py-1 font-mono">{event.targetName || '—'}</td>
                        <td className="px-2 py-1">{event.userEmail}</td>
                        <td className="px-2 py-1">{event.vaultName || '—'}</td>
                        <td
                          className={`px-2 py-1 ${
                            isProductionEnvironment(event.environmentName) &&
                            selectedEvent?.id !== event.id
                              ? 'text-warning font-semibold'
                              : ''
                          }`}
                        >
                          {event.environmentName || '—'}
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
                  onClick={() => setCurrentPage((p) => p - 1)}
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
                  onClick={() => setCurrentPage((p) => p + 1)}
                  aria-label="Next page"
                >
                  <ChevronRight size={12} />
                </Button>
              </div>
            </div>
          </div>

          {/* Detail Panel */}
          <div className="min-w-0">
            <Panel className="h-full">
              <div className="flex items-center gap-2 mb-2">
                <FileText size={14} strokeWidth={1.5} />
                <h2 className="text-win-section font-semibold">Event Details</h2>
              </div>

              {selectedEvent ? (
                <div className="space-y-2 text-win-body">
                  <div className="win-border-groove p-2">
                    <div className="text-win-small text-muted-foreground mb-1">Event ID</div>
                    <div className="font-mono text-win-small">{selectedEvent.id}</div>
                  </div>

                  <div className="win-border-groove p-2">
                    <div className="text-win-small text-muted-foreground mb-1">Timestamp</div>
                    <div>{formatTimestamp(selectedEvent.timestamp)}</div>
                  </div>

                  <div className="win-border-groove p-2">
                    <div className="text-win-small text-muted-foreground mb-1">Action</div>
                    <div className={`font-semibold ${actionColors[selectedEvent.action] || ''}`}>
                      {selectedEvent.action}
                    </div>
                  </div>

                  <div className="win-border-groove p-2">
                    <div className="text-win-small text-muted-foreground mb-1">User</div>
                    <div>{selectedEvent.userEmail}</div>
                    <div className="text-win-small text-muted-foreground font-mono">
                      {selectedEvent.userId}
                    </div>
                  </div>

                  <div className="win-border-groove p-2">
                    <div className="text-win-small text-muted-foreground mb-1">Target</div>
                    <div className="font-mono">{selectedEvent.targetName || 'N/A'}</div>
                    {selectedEvent.targetId && (
                      <div className="text-win-small text-muted-foreground font-mono">
                        {selectedEvent.targetId}
                      </div>
                    )}
                  </div>

                  <div className="win-border-groove p-2">
                    <div className="text-win-small text-muted-foreground mb-1">Location</div>
                    <div>
                      {selectedEvent.vaultName || '—'}
                      {selectedEvent.environmentName && (
                        <span
                          className={
                            isProductionEnvironment(selectedEvent.environmentName)
                              ? 'text-warning'
                              : ''
                          }
                        >
                          {' / '}
                          {selectedEvent.environmentName}
                        </span>
                      )}
                    </div>
                  </div>

                  <div className="win-border-groove p-2">
                    <div className="text-win-small text-muted-foreground mb-1">IP Address</div>
                    <div className="font-mono">{selectedEvent.ipAddress || 'Unknown'}</div>
                  </div>

                  <div className="win-border-groove p-2">
                    <div className="text-win-small text-muted-foreground mb-1">User Agent</div>
                    <div className="text-win-small break-all">
                      {selectedEvent.userAgent
                        ? selectedEvent.userAgent.length > 100
                          ? `${selectedEvent.userAgent.slice(0, 100)}…`
                          : selectedEvent.userAgent
                        : 'Unknown'}
                    </div>
                  </div>

                  {Object.keys(selectedEvent.metadata).length > 0 && (
                    <div className="win-border-groove p-2">
                      <div className="text-win-small text-muted-foreground mb-1">Metadata</div>
                      <pre className="font-mono text-win-small overflow-auto max-h-[80px] bg-input p-1">
                        {JSON.stringify(selectedEvent.metadata, null, 2)}
                      </pre>
                    </div>
                  )}
                </div>
              ) : (
                <div className="text-muted-foreground text-win-body py-4 text-center">
                  Select an event to view details.
                </div>
              )}
            </Panel>
          </div>
        </div>
      </div>
    </AppLayout>
  );
};

export default AuditPage;
