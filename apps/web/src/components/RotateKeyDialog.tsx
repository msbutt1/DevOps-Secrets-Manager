import { useEffect, useState } from 'react';
import type { CSSProperties } from 'react';
import { AlertTriangle, Check, KeyRound } from 'lucide-react';
import { Button, Input } from '@/components/win95';
import { DialogTitle } from '@/components/DialogTitle';
import { ApiRequestError } from '@/lib/api-client';
import { useDialog } from '@/hooks/use-dialog';
import { useRotateVaultKey } from '@/hooks/use-vaults';
import type { Vault } from '@/types/api';

/** Beyond this many the drawing stops growing and says so */
const MAX_BLOCKS = 240;

interface RotateKeyDialogProps {
  vault: Vault;
  /** How many secrets the vault holds, so that one block is one secret */
  secretCount: number;
  isOpen: boolean;
  onClose: () => void;
}

/**
 * Gives the vault a new data key. The server re-encrypts everything in one transaction, so there is
 * no progress to show: the blocks stay hatched until it answers, then change over in one sweep.
 */
export const RotateKeyDialog = ({ vault, secretCount, isOpen, onClose }: RotateKeyDialogProps) => {
  const rotate = useRotateVaultKey();
  const { isPending, isSuccess, error, data, reset } = rotate;
  // Closing would not cancel the rotation, so the dialog stays until the server answers
  const requestClose = () => {
    if (!isPending) onClose();
  };
  const dialogRef = useDialog<HTMLDivElement>(isOpen, requestClose);
  const [typed, setTyped] = useState('');

  useEffect(() => {
    if (!isOpen) return;
    setTyped('');
    reset();
  }, [isOpen, reset]);

  if (!isOpen) return null;
  // Only a clear refusal means nothing happened; a lost answer may hide a finished rotation
  const refused = error instanceof ApiRequestError && error.status < 500;
  const blocks = Math.min(secretCount, MAX_BLOCKS);

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-4">
      <div className="absolute inset-0 bg-foreground/20" onClick={requestClose} />
      <div
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby="rotate-key-title"
        className="relative z-10 win-border-raised bg-background w-full max-w-[440px] max-h-[90vh] overflow-auto animate-win-open"
      >
        <DialogTitle
          id="rotate-key-title"
          icon={KeyRound}
          title="Rotate Vault Key"
          onClose={requestClose}
          closeDisabled={isPending}
        />

        <div className="p-3 space-y-3 text-win-body">
          <p>
            This gives <strong>{vault.name}</strong> a new encryption key and re-encrypts every
            value in it, including earlier versions. The values stay the same and nothing that reads
            them has to change.
          </p>
          <p>
            If someone may have read a value, rotating this key does not help. Change that value at
            its source.
          </p>

          {blocks > 0 && (
            <div>
              <div
                className="rotate-grid win-border-sunken bg-input"
                data-phase={isSuccess ? 'done' : isPending ? 'working' : 'ready'}
                aria-hidden="true"
              >
                {Array.from({ length: blocks }, (_, i) => (
                  <span
                    key={i}
                    className="rotate-block"
                    style={{ '--at': i / blocks } as CSSProperties}
                  />
                ))}
              </div>
              <p className="mt-1 text-center text-muted-foreground">
                {secretCount > blocks
                  ? `The first ${blocks} of ${secretCount} secrets`
                  : `One block for each of the ${secretCount} ${secretCount === 1 ? 'secret' : 'secrets'} in this vault`}
              </p>
            </div>
          )}

          <div role="status" className="win-border-sunken px-2 py-1 min-h-[24px]">
            {isPending && 'Re-encrypting. This can take a moment for a large vault.'}
            {isSuccess && (
              <span className="flex items-center gap-1 text-success font-semibold">
                <Check size={12} aria-hidden="true" />
                Done. {data.secretsReencrypted} {data.secretsReencrypted === 1 ? 'value' : 'values'}{' '}
                re-encrypted.
              </span>
            )}
            {!isPending && !isSuccess && !error && 'Ready.'}
            {error && (refused ? 'The key was not changed.' : 'The result is unknown.')}
          </div>

          {error && (
            <p role="alert" className="flex items-start gap-2 text-warning">
              <AlertTriangle size={14} className="shrink-0 mt-[1px]" strokeWidth={1.5} />
              {refused
                ? error.message
                : 'The server did not confirm the rotation, and it may still have finished. Look for a key rotation in the audit log before you try again.'}
            </p>
          )}

          {!isSuccess && (
            <div>
              <label htmlFor="rotate-confirm" className="block mb-1">
                Type <strong className="font-mono">{vault.name}</strong> to confirm:
              </label>
              <Input
                id="rotate-confirm"
                value={typed}
                onChange={(e) => setTyped(e.target.value)}
                autoComplete="off"
                spellCheck={false}
                disabled={isPending}
              />
            </div>
          )}

          <div className="flex justify-end gap-2 pt-2 border-t border-border">
            {!isSuccess && (
              <Button
                disabled={typed !== vault.name || isPending}
                onClick={() => rotate.mutate(vault.id)}
              >
                {isPending ? 'Rotating...' : 'Rotate Key'}
              </Button>
            )}
            <Button onClick={requestClose} disabled={isPending}>
              {isSuccess ? 'Close' : 'Cancel'}
            </Button>
          </div>
        </div>
      </div>
    </div>
  );
};
