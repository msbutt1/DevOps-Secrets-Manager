import { DialogTitle } from '@/components/DialogTitle';
import { useEffect, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { Database, Key, Terminal } from 'lucide-react';
import type { LucideIcon } from 'lucide-react';
import { Button, Input } from '@/components/win95';
import { useDialog } from '@/hooks/use-dialog';
import { useVaults } from '@/hooks/use-vaults';
import { useCurrentOrganization } from '@/contexts/OrganizationContext';
import { searchApi } from '@/lib/api-client';
import { NAV_ITEMS } from '@/lib/navigation';

interface Target {
  id: string;
  label: string;
  detail: string;
  icon: LucideIcon;
  path: string;
}

/** Goes to a page, a vault or a secret by name. Only names are searched, never values. */
export const RunDialog = ({ onClose }: { onClose: () => void }) => {
  const dialogRef = useDialog<HTMLDivElement>(true, onClose);
  const navigate = useNavigate();
  const { currentOrganization } = useCurrentOrganization();
  const [term, setTerm] = useState('');
  const [debounced, setDebounced] = useState('');
  const [selected, setSelected] = useState(0);

  useEffect(() => {
    const timer = setTimeout(() => setDebounced(term.trim()), 200);
    return () => clearTimeout(timer);
  }, [term]);

  const canSearch = !currentOrganization?.mfaBlocked;
  const { data: vaults = [] } = useVaults(currentOrganization?.id, canSearch);
  const {
    data: secrets = [],
    isFetching,
    isError,
  } = useQuery({
    queryKey: ['search', debounced, currentOrganization?.id],
    queryFn: () => searchApi.secrets(debounced, currentOrganization?.id),
    enabled: canSearch && debounced.length > 0,
  });

  const wanted = term.trim().toLowerCase();
  const matches = (text: string) => text.toLowerCase().includes(wanted);
  const searching = wanted !== '' && (isFetching || debounced !== term.trim());
  const targets: Target[] = [
    ...NAV_ITEMS.filter((item) => matches(item.label)).map((item) => ({
      id: item.path,
      label: item.label,
      detail: 'Page',
      icon: item.icon,
      path: item.path,
    })),
    ...(canSearch ? vaults : [])
      .filter((vault) => matches(vault.name))
      .slice(0, 8)
      .map((vault) => ({
        id: vault.id,
        label: vault.name,
        detail: 'Vault',
        icon: Database,
        path: `/vaults/${vault.id}`,
      })),
    // Results of the previous term stay out while the next search runs
    ...(canSearch && wanted && !searching ? secrets : []).map((secret) => ({
      id: secret.secretId,
      label: secret.keyName,
      detail: `${secret.vaultName} / ${secret.environmentName}`,
      icon: Key,
      path: `/vaults/${secret.vaultId}?env=${encodeURIComponent(secret.environmentName)}&q=${encodeURIComponent(secret.keyName)}`,
    })),
  ];
  // Never negative: the list can be empty while a search runs
  const index = Math.max(0, Math.min(selected, targets.length - 1));

  const open = (target?: Target) => {
    if (!target) return;
    onClose();
    navigate(target.path);
  };

  const move = (next: number) => {
    setSelected(next);
    document.getElementById(`run-option-${next}`)?.scrollIntoView({ block: 'nearest' });
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-4">
      <div className="absolute inset-0 bg-foreground/20" onClick={onClose} />
      <div
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby="run-title"
        className="relative z-10 win-border-raised bg-background w-full max-w-[440px] animate-win-open"
      >
        <DialogTitle id="run-title" icon={Terminal} title="Run" onClose={onClose} />
        <form
          className="p-3 space-y-2 text-win-body"
          onSubmit={(e) => {
            e.preventDefault();
            open(targets[index]);
          }}
        >
          <label htmlFor="run-input" className="block">
            Type the name of a page, vault or secret, and Vault Console will open it.
          </label>
          <Input
            id="run-input"
            role="combobox"
            aria-expanded="true"
            aria-controls="run-options"
            aria-activedescendant={targets.length > 0 ? `run-option-${index}` : undefined}
            aria-autocomplete="list"
            autoComplete="off"
            spellCheck={false}
            value={term}
            onChange={(e) => {
              setTerm(e.target.value);
              setSelected(0);
            }}
            onKeyDown={(e) => {
              if (e.key === 'ArrowDown') {
                e.preventDefault();
                move(Math.min(index + 1, targets.length - 1));
              } else if (e.key === 'ArrowUp') {
                e.preventDefault();
                move(Math.max(index - 1, 0));
              }
            }}
          />
          <div className="win-border-sunken bg-input h-[220px] overflow-auto">
            <ul id="run-options" role="listbox" aria-label="Matches">
              {targets.map((target, i) => (
                <li
                  key={target.id}
                  id={`run-option-${i}`}
                  role="option"
                  aria-selected={i === index}
                  className={`flex items-center gap-2 px-2 py-1 min-h-[24px] cursor-pointer ${i === index ? 'win-selected' : ''}`}
                  onMouseMove={() => setSelected(i)}
                  onClick={() => open(target)}
                >
                  <target.icon size={12} strokeWidth={1.5} aria-hidden="true" />
                  <span className="truncate">{target.label}</span>
                  <span className="ml-auto truncate max-w-[50%]">{target.detail}</span>
                </li>
              ))}
            </ul>
            <p role="status" className="px-2 py-1 text-muted-foreground empty:hidden">
              {searching
                ? 'Searching secret names...'
                : isError && wanted
                  ? 'Secret names could not be searched. Try again in a moment.'
                  : targets.length === 0
                    ? `Nothing you can open matches “${term.trim()}”.`
                    : ''}
            </p>
          </div>
          <div className="flex justify-end gap-2 pt-2 border-t border-border">
            <Button type="submit" disabled={targets.length === 0}>
              Open
            </Button>
            <Button type="button" onClick={onClose}>
              Cancel
            </Button>
          </div>
        </form>
      </div>
    </div>
  );
};
