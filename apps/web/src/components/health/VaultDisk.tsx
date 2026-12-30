import { useMemo, useState } from 'react';
import type { CSSProperties, KeyboardEvent } from 'react';
import { describeStatus } from '@/lib/health-map';
import type { HealthMapSecret } from '@/types/api';

interface VaultDiskProps {
  environments: { id: string; name: string }[];
  /** This vault's secrets only */
  secrets: HealthMapSecret[];
  /** The environment shown in the table below */
  activeEnvironment: string;
  onOpen: (environment: string, keyName: string) => void;
  /** Offered on a gap; absent for people who cannot add secrets */
  onAdd?: (environment: string, keyName: string) => void;
}

/**
 * The vault's own blocks, one row per environment, with the same key in the same column. A gap is a
 * key that another environment has and this one does not, which is how a deploy to production
 * usually finds out.
 */
export const VaultDisk = ({
  environments,
  secrets,
  activeEnvironment,
  onOpen,
  onAdd,
}: VaultDiskProps) => {
  const { keys, cells, incomplete } = useMemo(() => {
    const found = new Map(secrets.map((s) => [`${s.environmentId}/${s.keyName}`, s]));
    const names = [...new Set(secrets.map((s) => s.keyName))].sort((a, b) => a.localeCompare(b));
    return {
      keys: names,
      cells: environments.map((env) => names.map((key) => found.get(`${env.id}/${key}`))),
      incomplete: names.filter((key) => environments.some((env) => !found.has(`${env.id}/${key}`)))
        .length,
    };
  }, [environments, secrets]);
  const [at, setAt] = useState({ row: 0, column: 0 });
  const [pointed, setPointed] = useState<string | null>(null);

  if (keys.length === 0) return null;
  // The grid can shrink while the page is open
  const stop = {
    row: Math.min(at.row, environments.length - 1),
    column: Math.min(at.column, keys.length - 1),
  };

  const label = (row: number, column: number) => {
    const secret = cells[row][column];
    const where = `${keys[column]} in ${environments[row].name}`;
    if (secret) return `${where}: ${describeStatus(secret)}`;
    return `${keys[column]} is not in ${environments[row].name}${onAdd ? '. Select to add it' : ''}`;
  };

  const onKeyDown = (event: KeyboardEvent<HTMLElement>) => {
    const moves: Record<string, [number, number]> = {
      ArrowRight: [stop.row, stop.column + 1],
      ArrowLeft: [stop.row, stop.column - 1],
      ArrowDown: [stop.row + 1, stop.column],
      ArrowUp: [stop.row - 1, stop.column],
      Home: [stop.row, 0],
      End: [stop.row, keys.length - 1],
    };
    const move = moves[event.key];
    if (!move) return;
    event.preventDefault();
    const row = Math.max(0, Math.min(move[0], environments.length - 1));
    const column = Math.max(0, Math.min(move[1], keys.length - 1));
    setAt({ row, column });
    event.currentTarget.querySelector<HTMLElement>(`[data-cell="${row}-${column}"]`)?.focus();
  };

  return (
    <section aria-labelledby="vault-disk-title" className="win-panel">
      <h2 id="vault-disk-title" className="mb-2 text-win-section font-semibold">
        Keys by environment
      </h2>
      <div
        className="vault-disk win-border-sunken bg-input"
        style={{ '--keys': keys.length } as CSSProperties}
        role="group"
        aria-labelledby="vault-disk-title"
        onKeyDown={onKeyDown}
        onMouseLeave={() => setPointed(null)}
        onBlur={() => setPointed(null)}
      >
        {environments.map((env, row) => (
          <div key={env.id} className="vault-disk-row">
            <span
              className={`vault-disk-label truncate ${env.name === activeEnvironment ? 'font-bold' : ''}`}
            >
              {env.name}
            </span>
            {keys.map((key, column) => {
              const secret = cells[row][column];
              const text = label(row, column);
              const props = {
                'data-cell': `${row}-${column}`,
                'aria-label': text,
                tabIndex: row === stop.row && column === stop.column ? 0 : -1,
                onMouseEnter: () => setPointed(text),
                onFocus: () => {
                  setPointed(text);
                  setAt({ row, column });
                },
              };
              return secret ? (
                <button
                  key={key}
                  type="button"
                  className="health-block"
                  data-state={secret.state}
                  onClick={() => onOpen(env.name, key)}
                  {...props}
                />
              ) : (
                <button
                  key={key}
                  type="button"
                  className="vault-disk-gap"
                  aria-disabled={!onAdd}
                  onClick={() => onAdd?.(env.name, key)}
                  {...props}
                />
              );
            })}
          </div>
        ))}
      </div>
      <p className="win-border-sunken mt-1 min-h-[24px] px-2 py-1 sm:truncate">
        {pointed ??
          (environments.length < 2
            ? `${keys.length} ${keys.length === 1 ? 'key' : 'keys'}. Add a second environment to compare them.`
            : incomplete === 0
              ? `All ${keys.length} keys are in every environment.`
              : `${incomplete} of ${keys.length} keys ${incomplete === 1 ? 'is' : 'are'} missing from at least one environment.`)}
      </p>
    </section>
  );
};
