import { useState, useEffect, useCallback, useRef } from 'react';
import type { CSSProperties } from 'react';
import { useDialog } from '@/hooks/use-dialog';
import { Button } from '@/components/win95';
import { DialogTitle } from '@/components/DialogTitle';
import { Seal } from '@/components/Seal';
import { isProductionEnvironment } from '@/lib/environments';
import { Eye, Copy, Check, AlertTriangle } from 'lucide-react';
import { expiryStatus } from '@/lib/expiry';

interface RevealSecretDialogProps {
  isOpen: boolean;
  secretName: string;
  /** Where the secret lives: the same name often exists in several environments */
  vaultName?: string;
  environmentName?: string;
  secretValue: string | null;
  /** Seconds to show the value before hiding it, as returned by the API */
  expiresIn?: number;
  /** The secret's own expiry date; expired values can still be revealed, with a warning */
  expiresAt?: string | null;
  isLoading?: boolean;
  onClose: () => void;
  onReveal: () => void;
}

/**
 * Revealing opens the same seals the value is stored under, once the server has answered. The
 * title bar then runs empty, and the value goes with it.
 */
export const RevealSecretDialog = ({
  isOpen,
  secretName,
  vaultName = 'This vault',
  environmentName,
  secretValue,
  expiresIn = 30,
  expiresAt,
  isLoading = false,
  onClose,
  onReveal,
}: RevealSecretDialogProps) => {
  const dialogRef = useDialog<HTMLDivElement>(isOpen, onClose);
  const [copied, setCopied] = useState(false);
  const [copyFailed, setCopyFailed] = useState(false);
  const [countdown, setCountdown] = useState(expiresIn);
  const [hasRevealed, setHasRevealed] = useState(false);

  // Reset state when dialog opens
  useEffect(() => {
    if (isOpen) {
      setCopied(false);
      setCopyFailed(false);
      setCountdown(expiresIn);
      setHasRevealed(false);
    }
  }, [isOpen, expiresIn]);

  const close = useRef(onClose);
  close.current = onClose;

  // Countdown timer when secret is revealed
  useEffect(() => {
    if (!secretValue || !isOpen) return;

    setHasRevealed(true);
    setCountdown(expiresIn);
    // Counted from a fixed deadline: browsers slow timers down in background tabs, and counting
    // ticks there would leave the value on screen for many times longer than promised
    const deadline = Date.now() + expiresIn * 1000;
    const check = () => {
      const remaining = Math.ceil((deadline - Date.now()) / 1000);
      setCountdown(Math.max(remaining, 0));
      if (remaining <= 0) close.current();
    };
    const timer = setInterval(check, 1000);
    document.addEventListener('visibilitychange', check);

    return () => {
      clearInterval(timer);
      document.removeEventListener('visibilitychange', check);
    };
  }, [secretValue, isOpen, expiresIn]);

  const handleCopy = useCallback(async () => {
    if (!secretValue) return;

    try {
      await navigator.clipboard.writeText(secretValue);
      setCopied(true);
      setCopyFailed(false);
      setTimeout(() => setCopied(false), 2000);
    } catch {
      setCopyFailed(true);
    }
  }, [secretValue]);

  if (!isOpen) return null;

  const shown = hasRevealed && secretValue !== null;
  const production = isProductionEnvironment(environmentName);

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-4">
      <div className="absolute inset-0 bg-foreground/20" onClick={onClose} />

      <div
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby="reveal-title"
        className="relative z-10 win-border-raised bg-background w-full max-w-[520px] max-h-[90vh] overflow-auto animate-win-open"
      >
        <DialogTitle
          id="reveal-title"
          icon={Eye}
          title={`Reveal ${secretName}`}
          onClose={onClose}
          className={shown ? 'drain' : ''}
          style={{ '--drain-seconds': `${expiresIn}s` } as CSSProperties}
        />

        <div className="p-3 space-y-3 text-win-body">
          {expiryStatus(expiresAt).state === 'expired' && (
            <p role="alert" className="flex items-start gap-2 text-warning">
              <AlertTriangle size={14} className="shrink-0 mt-[1px]" strokeWidth={1.5} />
              <span>
                <strong>Expired:</strong> this value expired on{' '}
                {new Date(expiresAt!).toLocaleDateString()}. It may no longer work; rotate it.
              </span>
            </p>
          )}

          <Seal title="Master key, held by the server" open={shown} depth={0}>
            <Seal title={`${vaultName}, vault key`} open={shown} depth={1}>
              <Seal title={environmentName ?? 'Value'} open={shown} depth={2}>
                <div className="win-border-sunken bg-input px-3 py-2 text-center">
                  <div className="font-mono font-semibold break-all">{secretName}</div>
                  <div className="reveal-slot">
                    {shown ? (
                      <div className="reveal-value font-mono break-all select-all">
                        {secretValue}
                      </div>
                    ) : (
                      <Button
                        onClick={onReveal}
                        disabled={isLoading}
                        className="flex items-center gap-2"
                      >
                        <Eye size={12} aria-hidden="true" />
                        {isLoading ? 'Decrypting...' : 'Reveal Secret Value'}
                      </Button>
                    )}
                  </div>
                </div>
              </Seal>
            </Seal>
          </Seal>

          <p className="text-center">
            {production && <strong className="text-warning">Production value. </strong>}
            Every reveal is logged. The value is hidden automatically after {expiresIn} seconds.
          </p>

          {copyFailed && (
            <p role="alert" className="text-center text-warning">
              Could not copy. Select the value and copy it by hand.
            </p>
          )}

          <div className="flex items-center justify-end gap-2 pt-2 border-t border-border">
            {shown && (
              <>
                <span className="mr-auto">
                  Hidden in <span className="font-semibold text-warning">{countdown}</span> seconds
                </span>
                <Button onClick={handleCopy} className="flex items-center justify-center gap-2">
                  {copied ? (
                    <Check size={12} aria-hidden="true" />
                  ) : (
                    <Copy size={12} aria-hidden="true" />
                  )}
                  {copied ? 'Copied to Clipboard' : 'Copy to Clipboard'}
                </Button>
              </>
            )}
            <Button onClick={onClose}>Close</Button>
          </div>
        </div>
      </div>
    </div>
  );
};
