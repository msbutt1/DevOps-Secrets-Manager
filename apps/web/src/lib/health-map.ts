import type { HealthMapSecret, HealthState } from '@/types/api';

/** Most urgent first; also the order of the legend. */
export const HEALTH_STATES: { state: HealthState; label: string }[] = [
  { state: 'expired', label: 'Expired' },
  { state: 'overdue', label: 'Overdue' },
  { state: 'soon', label: 'Due soon' },
  { state: 'ok', label: 'On schedule' },
  { state: 'none', label: 'No schedule' },
];

const URGENCY = new Map(HEALTH_STATES.map(({ state }, index) => [state, index]));

const date = (value: string) =>
  new Date(value).toLocaleDateString('en-US', { year: 'numeric', month: 'short', day: 'numeric' });

/** Says in words what a block's colour and pattern mean, with the date that decides it. */
export function describeHealth(secret: HealthMapSecret, now = Date.now()): string {
  const { state, expiresAt, rotationDueAt } = secret;
  if (state === 'expired' && expiresAt) return `Expired ${date(expiresAt)}`;
  if (state === 'overdue' && rotationDueAt) return `Rotation was due ${date(rotationDueAt)}`;
  const next = [
    expiresAt && { at: expiresAt, text: 'Expires' },
    rotationDueAt && { at: rotationDueAt, text: 'Rotation due' },
  ]
    .filter((entry): entry is { at: string; text: string } => !!entry)
    .filter((entry) => new Date(entry.at).getTime() > now)
    .sort((a, b) => a.at.localeCompare(b.at))[0];
  return next ? `${next.text} ${date(next.at)}` : 'No expiry date or rotation interval';
}

export interface HealthVault {
  id: string;
  name: string;
  secrets: HealthMapSecret[];
}

/** Groups by vault, keeping the order the API sent. */
export function groupByVault(secrets: HealthMapSecret[]): HealthVault[] {
  const vaults = new Map<string, HealthVault>();
  for (const secret of secrets) {
    let vault = vaults.get(secret.vaultId);
    if (!vault) {
      vault = { id: secret.vaultId, name: secret.vaultName, secrets: [] };
      vaults.set(secret.vaultId, vault);
    }
    vault.secrets.push(secret);
  }
  return [...vaults.values()];
}

export function countByState(secrets: HealthMapSecret[]): Record<HealthState, number> {
  const counts = { expired: 0, overdue: 0, soon: 0, ok: 0, none: 0 };
  for (const { state } of secrets) counts[state] += 1;
  return counts;
}

export function byUrgency(secrets: HealthMapSecret[]): HealthMapSecret[] {
  return [...secrets].sort(
    (a, b) =>
      (URGENCY.get(a.state) ?? 0) - (URGENCY.get(b.state) ?? 0) ||
      a.keyName.localeCompare(b.keyName),
  );
}

export const secretPath = (secret: HealthMapSecret) =>
  `/vaults/${secret.vaultId}?env=${encodeURIComponent(secret.environmentName)}&q=${encodeURIComponent(secret.keyName)}`;
