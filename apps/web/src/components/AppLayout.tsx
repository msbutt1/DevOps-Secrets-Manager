import { ReactNode, useCallback, useEffect, useState } from 'react';
import { Link, useLocation } from 'react-router-dom';
import { AlertTriangle, LogOut, Search } from 'lucide-react';
import { useAuth } from '@/contexts/AuthContext';
import { Button } from '@/components/win95';
import { OrganizationSwitcher } from '@/components/OrganizationSwitcher';
import { RunDialog } from '@/components/RunDialog';
import { Mark, Taskbar } from '@/components/Taskbar';
import { NAV_ITEMS, isActivePath } from '@/lib/navigation';

interface AppLayoutProps {
  children: ReactNode;
}

const demoBanner = import.meta.env.VITE_DEMO_BANNER;

export const AppLayout = ({ children }: AppLayoutProps) => {
  const { user, logout } = useAuth();
  const location = useLocation();
  const [running, setRunning] = useState(false);
  const closeRun = useCallback(() => setRunning(false), []);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (!(event.ctrlKey || event.metaKey) || event.altKey || event.shiftKey) return;
      if (event.key.toLowerCase() !== 'k') return;
      event.preventDefault();
      // Not on top of another dialog, which may hold unsaved input or a revealed value
      if (!document.querySelector('[role="dialog"]')) setRunning(true);
    };
    document.addEventListener('keydown', onKeyDown);
    return () => document.removeEventListener('keydown', onKeyDown);
  }, []);

  return (
    <div className="min-h-dvh w-full overflow-x-clip bg-background flex flex-col">
      <a href="#content" className="skip-link">
        Skip to content
      </a>
      <header className="win-title-bar min-h-[26px] gap-2 !px-2">
        <div className="flex items-center gap-2">
          <Mark />
          <span className="whitespace-nowrap">Vault Console</span>
        </div>
        <div className="flex items-center gap-3 min-w-0 font-normal">
          <OrganizationSwitcher />
          {user && <span className="hidden sm:inline truncate max-w-[240px]">{user.email}</span>}
        </div>
      </header>

      {/* On a phone the Start menu holds these */}
      <div className="hidden sm:flex win-border-raised bg-background border-t-0 w-full items-center px-1 py-[2px] gap-1">
        <nav aria-label="Main" className="flex items-center">
          {NAV_ITEMS.map((item) => {
            const active = isActivePath(location.pathname, item.path);
            return (
              <Link
                key={item.path}
                to={item.path}
                aria-current={active ? 'page' : undefined}
                className={`flex shrink-0 items-center gap-1 px-2 md:px-3 min-h-[26px] text-win-body border-2 border-transparent hover:bg-primary/10 ${
                  active ? 'win-border-sunken bg-secondary' : ''
                }`}
              >
                <item.icon size={12} strokeWidth={1.5} aria-hidden="true" />
                <span>{item.label}</span>
              </Link>
            );
          })}
        </nav>
        <div className="flex-1" />
        <button
          className="win-input hidden md:flex items-center gap-2 min-h-[26px] w-[200px] text-muted-foreground"
          onClick={() => setRunning(true)}
        >
          <Search size={12} strokeWidth={1.5} aria-hidden="true" />
          <span>Find anything</span>
          <kbd className="ml-auto font-system">Ctrl K</kbd>
        </button>
        <Button
          className="!min-w-0 !px-2 min-h-[26px] flex shrink-0 items-center gap-1"
          onClick={() => logout()}
        >
          <LogOut size={12} strokeWidth={1.5} aria-hidden="true" />
          <span>Logout</span>
        </Button>
      </div>

      {/* A demo deployment says so: see docs/operations.md */}
      {demoBanner && (
        <div
          role="status"
          className="win-border-raised border-t-0 bg-warning/15 px-2 py-1 text-win-small flex items-center gap-2"
        >
          <AlertTriangle size={12} className="text-warning shrink-0" strokeWidth={1.5} />
          <span>{demoBanner}</span>
        </div>
      )}

      <main id="content" tabIndex={-1} className="flex-1 w-full min-w-0 p-win-sm outline-none">
        {children}
      </main>

      <Taskbar onRun={() => setRunning(true)} onLogout={() => logout()} />
      {running && <RunDialog onClose={closeRun} />}
    </div>
  );
};
