import { Building, Database, FileText, Home, Settings } from 'lucide-react';

/** The console's pages, shared by the menu bar, the Start menu and the Run dialog. */
export const NAV_ITEMS = [
  { path: '/', label: 'Dashboard', icon: Home },
  { path: '/vaults', label: 'Vaults', icon: Database },
  { path: '/audit', label: 'Audit Log', icon: FileText },
  { path: '/organization', label: 'Organization', icon: Building },
  { path: '/settings', label: 'Settings', icon: Settings },
];

export const isActivePath = (current: string, path: string) =>
  current === path || (path !== '/' && current.startsWith(path));
