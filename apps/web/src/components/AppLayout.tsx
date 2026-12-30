import { ReactNode, useCallback, useEffect, useState } from 'react';
import { Link, useLocation } from 'react-router-dom';
import { AlertTriangle, LogOut, Search } from 'lucide-react';
import type { LucideIcon } from 'lucide-react';
import { useAuth } from '@/contexts/AuthContext';
import { Button } from '@/components/win95';
import { OrganizationSwitcher } from '@/components/OrganizationSwitcher';
import { RunDialog } from '@/components/RunDialog';
import { Mark, Taskbar } from '@/components/Taskbar';
import { NAV_ITEMS, isActivePath } from '@/lib/navigation';

interface AppLayoutProps {
  /** The page's name: the window title and the page's h1 */
  title: string;
  icon: LucideIcon;
  /** One line under the title bar: what the page is for, or a way back */
  description?: ReactNode;
  /** Buttons for the whole page, to the right of the description */
  actions?: ReactNode;
  /** Totals, as equal cells of a status strip */
  status?: ReactNode[];
  children: ReactNode;
}

const demoBanner = import.meta.env.VITE_DEMO_BANNER;

/**
 * The console as a desktop: a menu bar, one window for the page, and the taskbar. A page is never
 * more than one window, because a window inside a window means "encrypted by".
 */
export const AppLayout = ({
  title,
  icon: Icon,
  description,
  actions,
  status,
  children,
}: AppLayoutProps) => {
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
    <div className="min-h-dvh w-full overflow-x-clip bg-desktop flex flex-col">
      <a href="#content" className="skip-link">
        Skip to content
      </a>
      <header className="win-border-raised bg-background flex w-full items-center gap-1 px-1 py-[2px]">
        <span className="flex items-center gap-2 px-1 font-semibold whitespace-nowrap">
          <Mark size={16} />
          <span className="sm:hidden lg:inline">Vault Console</span>
        </span>
        {/* On a phone the Start menu holds these */}
        <nav aria-label="Main" className="hidden sm:flex items-center">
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
        <OrganizationSwitcher />
        {user && (
          <span className="hidden xl:inline truncate max-w-[220px] px-2 text-muted-foreground">
            {user.email}
          </span>
        )}
        <button
          className="win-input flex items-center gap-2 min-h-[26px] sm:hidden md:flex md:w-[180px] text-muted-foreground"
          onClick={() => setRunning(true)}
        >
          <Search size={12} strokeWidth={1.5} aria-hidden="true" />
          <span>Find anything</span>
          <kbd className="ml-auto hidden font-system md:inline">Ctrl K</kbd>
        </button>
        <Button
          className="!min-w-0 !px-2 min-h-[26px] hidden sm:flex shrink-0 items-center gap-1"
          onClick={() => logout()}
        >
          <LogOut size={12} strokeWidth={1.5} aria-hidden="true" />
          <span>Logout</span>
        </Button>
      </header>

      {/* A demo deployment says so: see docs/operations.md */}
      {demoBanner && (
        <div
          role="status"
          className="win-border-raised border-t-0 bg-background px-2 py-1 text-win-small flex items-center justify-center gap-2"
        >
          <AlertTriangle size={12} className="text-warning shrink-0" strokeWidth={1.5} />
          <span>{demoBanner}</span>
        </div>
      )}

      <main
        id="content"
        tabIndex={-1}
        className="flex-1 mx-auto w-full max-w-[1360px] min-w-0 p-win-sm sm:p-win-lg outline-none"
      >
        <div className="win-border-raised bg-background">
          <div className="win-title-bar min-h-[26px] !px-2">
            <div className="flex min-w-0 items-center gap-2">
              <Icon size={14} strokeWidth={1.5} className="shrink-0" aria-hidden="true" />
              <h1 className="truncate text-win-section">{title}</h1>
            </div>
          </div>
          {(description || actions) && (
            <div className="flex flex-wrap items-center justify-between gap-2 px-2 pt-2">
              <div className="min-w-0 text-win-body text-muted-foreground">{description}</div>
              {actions && <div className="flex flex-wrap gap-1">{actions}</div>}
            </div>
          )}
          {status && (
            <div className="status-strip px-2 pt-2">
              {status.map((cell, index) => (
                <div key={index} className="win-border-sunken px-2 py-[3px] text-center">
                  {cell}
                </div>
              ))}
            </div>
          )}
          <div className="p-2">{children}</div>
        </div>
      </main>

      <Taskbar onRun={() => setRunning(true)} onLogout={() => logout()} />
      {running && <RunDialog onClose={closeRun} />}
    </div>
  );
};
