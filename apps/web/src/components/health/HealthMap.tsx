import { memo, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { KeyboardEvent, SyntheticEvent } from 'react';
import { Link } from 'react-router-dom';
import { Grid3x3 } from 'lucide-react';
import { Button, Panel } from '@/components/win95';
import {
  HEALTH_STATES,
  byUrgency,
  byWorst,
  countByState,
  describeStatus,
  groupByVault,
  needsAttention,
  secretPath,
} from '@/lib/health-map';
import type { HealthVault } from '@/lib/health-map';
import type { HealthMap as HealthMapData, HealthMapSecret, HealthState } from '@/types/api';

const MAX_LIST_ROWS = 200;

const blockLabel = (s: HealthMapSecret) =>
  `${s.keyName}, ${s.vaultName} / ${s.environmentName}: ${describeStatus(s)}`;

/** Memoized: moving the pointer changes the readout below, not up to 5000 blocks. */
const VaultRows = memo(({ vaults, demo }: { vaults: HealthVault[]; demo: boolean }) => (
  <>
    {vaults.map((vault, vaultIndex) => (
      <li key={vault.id} className="health-row">
        {demo ? (
          <span className="truncate font-semibold">{vault.name}</span>
        ) : (
          <Link
            to={`/vaults/${vault.id}`}
            className="flex min-h-[24px] items-center text-info hover:underline"
          >
            <span className="truncate">{vault.name}</span>
          </Link>
        )}
        <ul className="health-blocks" aria-label={`Secrets in ${vault.name}`}>
          {vault.secrets.map((secret, index) => {
            const block = {
              className: 'health-block',
              'data-state': secret.state,
              'data-id': secret.secretId,
              'aria-label': blockLabel(secret),
              // One tab stop for the whole map; arrow keys move between blocks
              tabIndex: vaultIndex === 0 && index === 0 ? 0 : -1,
            };
            return (
              <li key={secret.secretId}>
                {demo ? (
                  <button type="button" {...block} />
                ) : (
                  <Link to={secretPath(secret)} {...block} />
                )}
              </li>
            );
          })}
        </ul>
      </li>
    ))}
  </>
));
VaultRows.displayName = 'VaultRows';

/**
 * Every secret the user can see as one block, in the manner of a disk map: its colour and
 * pattern say whether it is expired, overdue, due soon, on schedule or has no schedule.
 */
export const HealthMap = ({
  data,
  demo = false,
}: {
  data: HealthMapData;
  /** Example data on the public page: blocks answer but lead nowhere */
  demo?: boolean;
}) => {
  const { secrets, total } = data;
  const [filter, setFilter] = useState<HealthState | null>(null);
  const [view, setView] = useState<'map' | 'list'>('map');
  const [pointed, setPointed] = useState<string | null>(null);
  const mapRef = useRef<HTMLUListElement>(null);
  const tabStop = useRef<HTMLElement | null>(null);

  const vaults = useMemo(() => byWorst(groupByVault(secrets)), [secrets]);
  const counts = useMemo(() => countByState(secrets), [secrets]);
  const byId = useMemo(() => new Map(secrets.map((s) => [s.secretId, s])), [secrets]);
  const listed = useMemo(
    () => byUrgency(filter ? secrets.filter((s) => s.state === filter) : secrets),
    [secrets, filter],
  );

  // A refresh can remove the block the arrow keys last reached, or add one before the first
  useLayoutEffect(() => {
    const blocks = mapRef.current?.querySelectorAll<HTMLElement>('.health-block');
    if (!blocks?.length) return;
    if (!tabStop.current?.isConnected) tabStop.current = blocks[0];
    blocks.forEach((el) => {
      const wanted = el === tabStop.current ? '0' : '-1';
      if (el.getAttribute('tabindex') !== wanted) el.setAttribute('tabindex', wanted);
    });
  }, [vaults, view]);

  const attention = secrets.filter(needsAttention).length;
  const current = pointed ? byId.get(pointed) : undefined;

  const point = (event: SyntheticEvent) => {
    const id = (event.target as HTMLElement).dataset.id;
    if (id) setPointed(id);
  };

  const onKeyDown = (event: KeyboardEvent) => {
    const from = event.target as HTMLElement;
    if (!from.dataset.id || !mapRef.current) return;
    const selector = filter ? `.health-block[data-state="${filter}"]` : '.health-block';
    const blocks = Array.from(mapRef.current.querySelectorAll<HTMLElement>(selector));
    const index = blocks.indexOf(from);
    const box = from.getBoundingClientRect();
    // The closest block in the nearest row above or below
    const vertical = (direction: 1 | -1) => {
      const ordered =
        direction === 1 ? blocks.slice(index + 1) : blocks.slice(0, Math.max(index, 0)).reverse();
      const beyond = ordered
        .map((el) => ({ el, rect: el.getBoundingClientRect() }))
        .filter(({ rect }) => (rect.top - box.top) * direction > 1);
      const row = beyond.filter(({ rect }) => Math.abs(rect.top - beyond[0].rect.top) < 1);
      return row.sort(
        (a, b) => Math.abs(a.rect.left - box.left) - Math.abs(b.rect.left - box.left),
      )[0]?.el;
    };
    const moves: Record<string, () => HTMLElement | undefined> = {
      ArrowRight: () => blocks[index + 1],
      ArrowLeft: () => blocks[index - 1],
      ArrowDown: () => vertical(1),
      ArrowUp: () => vertical(-1),
      Home: () => blocks[0],
      End: () => blocks[blocks.length - 1],
    };
    if (!moves[event.key]) return;
    event.preventDefault();
    const next = moves[event.key]();
    if (!next) return;
    tabStop.current?.setAttribute('tabindex', '-1');
    tabStop.current = next;
    next.setAttribute('tabindex', '0');
    next.focus();
  };

  return (
    <Panel>
      <div className="flex items-center justify-between gap-2 mb-2 min-h-[28px]">
        <div className="flex items-center gap-2 min-w-0">
          <Grid3x3 size={14} strokeWidth={1.5} className="shrink-0" />
          <h2 className="text-win-section font-semibold">Secret Health</h2>
        </div>
        {secrets.length > 0 && (
          <Button
            className="!min-w-0"
            onClick={() => setView((v) => (v === 'map' ? 'list' : 'map'))}
          >
            {view === 'map' ? 'Show as list' : 'Show as map'}
          </Button>
        )}
      </div>

      {secrets.length === 0 ? (
        <p className="win-border-sunken bg-input px-2 py-6 text-center text-win-body text-muted-foreground">
          No secrets yet. Each one you add appears here as a block.
        </p>
      ) : (
        <>
          {view === 'map' ? (
            <ul
              ref={mapRef}
              className="health-map win-border-sunken bg-input"
              data-long={secrets.length > 200 ? '' : undefined}
              data-filter={filter ?? undefined}
              onMouseOver={point}
              onFocus={point}
              onMouseLeave={() => setPointed(null)}
              onBlur={() => setPointed(null)}
              onKeyDown={onKeyDown}
            >
              <VaultRows vaults={vaults} demo={demo} />
            </ul>
          ) : (
            <div className="win-border-sunken bg-input overflow-auto max-h-[320px]">
              <table className="w-full min-w-[520px] text-left text-win-body">
                <thead>
                  <tr className="bg-secondary border-b border-border">
                    <th className="text-left px-2 py-1 font-semibold">Secret</th>
                    <th className="text-left px-2 py-1 font-semibold">Vault / environment</th>
                    <th className="text-left px-2 py-1 font-semibold">Status</th>
                  </tr>
                </thead>
                <tbody>
                  {listed.slice(0, MAX_LIST_ROWS).map((secret) => (
                    <tr key={secret.secretId} className="border-b border-border/50">
                      <td className="px-2 py-1">
                        {demo ? (
                          <span className="font-mono break-all">{secret.keyName}</span>
                        ) : (
                          <Link
                            to={secretPath(secret)}
                            className="font-mono text-info hover:underline break-all"
                          >
                            {secret.keyName}
                          </Link>
                        )}
                      </td>
                      <td className="px-2 py-1">
                        {secret.vaultName} / {secret.environmentName}
                      </td>
                      <td className="px-2 py-1">
                        <span className="flex items-center gap-2">
                          <span
                            className="health-swatch"
                            data-state={secret.state}
                            aria-hidden="true"
                          />
                          {describeStatus(secret)}
                        </span>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
              {listed.length > MAX_LIST_ROWS && (
                <p className="px-2 py-1 text-win-small text-muted-foreground">
                  Showing the {MAX_LIST_ROWS} most urgent of {listed.length}.
                </p>
              )}
            </div>
          )}

          <div className="win-border-sunken mt-1 px-2 py-1 text-win-body min-h-[24px] sm:truncate">
            {current ? (
              <>
                <span className="font-mono font-semibold">{current.keyName}</span> in{' '}
                {current.vaultName} / {current.environmentName}. {describeStatus(current)}.
              </>
            ) : (
              <>
                {secrets.length < total
                  ? `Showing ${secrets.length} of ${total} secrets.`
                  : `${total} ${total === 1 ? 'secret' : 'secrets'} in ${vaults.length} ${vaults.length === 1 ? 'vault' : 'vaults'}.`}{' '}
                {attention === 0
                  ? secrets.length < total
                    ? 'None of these need attention.'
                    : 'None need attention.'
                  : `${attention} ${attention === 1 ? 'needs' : 'need'} attention.`}
              </>
            )}
          </div>

          <div
            className="grid grid-cols-1 sm:grid-cols-5 gap-1 mt-1"
            role="group"
            aria-label="Filter by status"
          >
            {HEALTH_STATES.map(({ state, label }) => (
              <button
                key={state}
                className="win-button win-toggle !min-w-0 sm:!px-1 min-h-[26px] flex items-center gap-2 sm:justify-center"
                aria-pressed={filter === state}
                onClick={() => setFilter((f) => (f === state ? null : state))}
              >
                <span className="health-swatch" data-state={state} aria-hidden="true" />
                <span className="truncate">{label}</span>
                <span className="font-semibold ml-auto sm:ml-0">{counts[state]}</span>
              </button>
            ))}
          </div>
        </>
      )}
    </Panel>
  );
};
