import { useSyncExternalStore } from 'react';
import { onAuthChange } from '@/lib/api-client';

export interface RecentVault {
  id: string;
  name: string;
}

const MAX_RECENT = 4;

// In memory only: vault names should not outlive the session in browser storage
let recent: RecentVault[] = [];
const listeners = new Set<() => void>();

const set = (next: RecentVault[]) => {
  recent = next;
  listeners.forEach((listener) => listener());
};

/** Adds a vault to the taskbar, or updates its name in place so buttons do not jump around. */
export function rememberVault({ id, name }: RecentVault) {
  const index = recent.findIndex((v) => v.id === id);
  if (index === -1) set([...recent, { id, name }].slice(-MAX_RECENT));
  else if (recent[index].name !== name) set(recent.map((v) => (v.id === id ? { id, name } : v)));
}

export function forgetVault(id: string) {
  if (recent.some((v) => v.id === id)) set(recent.filter((v) => v.id !== id));
}

export const clearRecentVaults = () => set([]);

onAuthChange((authenticated) => {
  if (!authenticated) clearRecentVaults();
});

export const useRecentVaults = () =>
  useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    () => recent,
  );
