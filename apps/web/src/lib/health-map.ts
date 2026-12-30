import type { HealthMapSecret, HealthState } from '@/types/api';

/** Most urgent first; also the order of the legend. */
export const HEALTH_STATES: { state: HealthState; label: string }[] = [
  { state: 'expired', label: 'Expired' },
  { state: 'overdue', label: 'Overdue' },
  { state: 'soon', label: 'Due soon' },
  { state: 'ok', label: 'On schedule' },
  { state: 'none', label: 'No schedule' },
];

const DAY_MS = 24 * 60 * 60 * 1000;

/** The API's own rule, for places that hold a secret but not its health; keep the two in step. */
export function classifyHealth(
  expiresAt: string | null | undefined,
  rotationDueAt: string | null | undefined,
  now = Date.now(),
): HealthState {
  const expiry = expiresAt ? Date.parse(expiresAt) - now : Infinity;
  const rotation = rotationDueAt ? Date.parse(rotationDueAt) - now : Infinity;
  if (expiry <= 0) return 'expired';
  if (rotation <= 0) return 'overdue';
  if (expiry <= 14 * DAY_MS || rotation <= 7 * DAY_MS) return 'soon';
  return expiresAt || rotationDueAt ? 'ok' : 'none';
}

const URGENCY = new Map(HEALTH_STATES.map(({ state }, index) => [state, index]));

const date = (value: string) =>
  new Date(value).toLocaleDateString('en-US', { year: 'numeric', month: 'short', day: 'numeric' });

/** What the wording depends on; the rest of a secret does not matter to it. */
export type HealthDates = Pick<HealthMapSecret, 'state' | 'expiresAt' | 'rotationDueAt'>;

/** Says in words what a block's colour and pattern mean, with the date that decides it. */
export function describeHealth(secret: HealthDates, now = Date.now()): string {
  const { state, expiresAt, rotationDueAt } = secret;
  if (state === 'expired' && expiresAt) return `Expired ${date(expiresAt)}`;
  if (state === 'overdue' && rotationDueAt) return `Rotation was due ${date(rotationDueAt)}`;
  const next = [
    expiresAt && { at: expiresAt, text: 'Expires', past: 'Expired' },
    rotationDueAt && { at: rotationDueAt, text: 'Rotation due', past: 'Rotation was due' },
  ]
    .filter((entry): entry is { at: string; text: string; past: string } => !!entry)
    .sort((a, b) => Date.parse(a.at) - Date.parse(b.at))[0];
  if (!next) return 'No expiry date or rotation interval';
  // The date can pass while the page is open, before the state is fetched again
  return `${Date.parse(next.at) > now ? next.text : next.past} ${date(next.at)}`;
}

/** The same, for places where only colour would set "due soon" apart from "on schedule". */
export function describeStatus(secret: HealthDates): string {
  return describeHealth(secret) + (secret.state === 'soon' ? ' (due soon)' : '');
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

/** The vault with the most urgent secret first; otherwise the order stays. */
export function byWorst(vaults: HealthVault[]): HealthVault[] {
  const worst = (vault: HealthVault) =>
    Math.min(...vault.secrets.map((s) => URGENCY.get(s.state) ?? 0));
  return [...vaults].sort((a, b) => worst(a) - worst(b));
}

export const needsAttention = ({ state }: { state: HealthState }) =>
  state === 'expired' || state === 'overdue' || state === 'soon';

export function countByState(secrets: HealthMapSecret[]): Record<HealthState, number> {
  const counts = { expired: 0, overdue: 0, soon: 0, ok: 0, none: 0 };
  for (const { state } of secrets) counts[state] += 1;
  return counts;
}

type HasState = Pick<HealthMapSecret, 'state'>;
export const compareUrgency = (a: HasState, b: HasState) =>
  (URGENCY.get(a.state) ?? 0) - (URGENCY.get(b.state) ?? 0);

export function byUrgency(secrets: HealthMapSecret[]): HealthMapSecret[] {
  return [...secrets].sort((a, b) => compareUrgency(a, b) || a.keyName.localeCompare(b.keyName));
}

export const secretPath = (secret: HealthMapSecret) =>
  `/vaults/${secret.vaultId}?env=${encodeURIComponent(secret.environmentName)}&q=${encodeURIComponent(secret.keyName)}`;
