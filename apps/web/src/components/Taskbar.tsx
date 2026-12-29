import { useEffect, useRef, useState } from 'react';
import type { KeyboardEvent } from 'react';
import { Link, useLocation, useNavigate } from 'react-router-dom';
import { Database, LogOut, Terminal } from 'lucide-react';
import { NAV_ITEMS } from '@/lib/navigation';
import { useRecentVaults } from '@/lib/recent-vaults';

/** The product's own mark: a window with a padlock, as in favicon.svg. */
export const Mark = ({ size = 14 }: { size?: number }) => (
  <img src="/favicon.svg" width={size} height={size} alt="" className="shrink-0" />
);

const Clock = () => {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const timer = setInterval(() => setNow(new Date()), 10_000);
    return () => clearInterval(timer);
  }, []);
  return (
    <time
      dateTime={now.toISOString()}
      title={now.toLocaleDateString(undefined, { dateStyle: 'full' })}
      className="win-border-sunken px-2 py-[3px] whitespace-nowrap"
    >
      {now.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' })}
    </time>
  );
};

interface TaskbarProps {
  onRun: () => void;
  onLogout: () => void;
}

export const Taskbar = ({ onRun, onLogout }: TaskbarProps) => {
  const [open, setOpen] = useState(false);
  const container = useRef<HTMLDivElement>(null);
  const startButton = useRef<HTMLButtonElement>(null);
  const navigate = useNavigate();
  const location = useLocation();
  const vaults = useRecentVaults();

  const items = () =>
    Array.from(container.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? []);

  useEffect(() => {
    if (!open) return;
    items()[0]?.focus();
    const onPointer = (event: MouseEvent) => {
      if (!container.current?.contains(event.target as Node)) setOpen(false);
    };
    document.addEventListener('mousedown', onPointer);
    return () => document.removeEventListener('mousedown', onPointer);
  }, [open]);

  const choose = (action: () => void) => {
    setOpen(false);
    // Focus goes back first, so a dialog opened by the action returns it here when it closes
    startButton.current?.focus();
    action();
  };

  const onMenuKeyDown = (event: KeyboardEvent) => {
    const all = items();
    const index = all.indexOf(document.activeElement as HTMLElement);
    const targets: Record<string, number> = {
      ArrowDown: (index + 1) % all.length,
      ArrowUp: (index - 1 + all.length) % all.length,
      Home: 0,
      End: all.length - 1,
    };
    if (event.key === 'Escape' || event.key === 'Tab') {
      if (event.key === 'Escape') event.preventDefault();
      setOpen(false);
      startButton.current?.focus();
    } else if (event.key in targets) {
      event.preventDefault();
      all[targets[event.key]]?.focus();
    }
  };

  const entries = [
    ...NAV_ITEMS.map((item) => ({ ...item, action: () => navigate(item.path) })),
    null,
    { label: 'Run...', icon: Terminal, action: onRun, hint: 'Ctrl K' },
    { label: 'Log Out', icon: LogOut, action: onLogout },
  ];

  return (
    <footer className="taskbar win-border-raised bg-background sticky bottom-0 z-40 flex w-full items-center gap-1 px-1 py-[2px] text-win-body">
      <div ref={container} className="relative shrink-0">
        {open && (
          <div className="absolute bottom-full left-0 mb-[2px] win-menu flex p-[2px] w-[220px]">
            <div className="start-strip" aria-hidden="true">
              Vault Console {__APP_VERSION__}
            </div>
            <div
              role="menu"
              id="start-menu"
              aria-label="Start"
              className="flex-1"
              onKeyDown={onMenuKeyDown}
            >
              {entries.map((entry, index) =>
                entry ? (
                  <button
                    key={entry.label}
                    role="menuitem"
                    tabIndex={-1}
                    className="win-menu-item w-full text-left"
                    onClick={() => choose(entry.action)}
                  >
                    <entry.icon size={14} strokeWidth={1.5} aria-hidden="true" />
                    <span>{entry.label}</span>
                    {'hint' in entry && (
                      <span className="ml-auto" aria-hidden="true">
                        {entry.hint}
                      </span>
                    )}
                  </button>
                ) : (
                  <div key={`separator-${index}`} role="separator" className="win-menu-separator" />
                ),
              )}
            </div>
          </div>
        )}
        <button
          ref={startButton}
          className="win-start-button"
          aria-haspopup="menu"
          aria-expanded={open}
          aria-controls={open ? 'start-menu' : undefined}
          onClick={() => setOpen((value) => !value)}
        >
          <Mark />
          Start
        </button>
      </div>

      <nav aria-label="Open vaults" className="flex min-w-0 flex-1 gap-1">
        {vaults.map((vault) => {
          const active = location.pathname.startsWith(`/vaults/${vault.id}`);
          return (
            <Link
              key={vault.id}
              to={`/vaults/${vault.id}`}
              aria-current={active ? 'page' : undefined}
              className={`task-button ${active ? 'win-border-sunken bg-secondary font-semibold' : 'win-border-raised'}`}
            >
              <Database size={12} strokeWidth={1.5} className="shrink-0" aria-hidden="true" />
              <span className="truncate">{vault.name}</span>
            </Link>
          );
        })}
      </nav>
      <Clock />
    </footer>
  );
};
