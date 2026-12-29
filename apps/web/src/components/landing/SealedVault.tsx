import { useState } from 'react';
import type { ReactNode } from 'react';
import { Lock, LockOpen } from 'lucide-react';

const LAYERS = ['server', 'vault', 'value'] as const;
type Layer = (typeof LAYERS)[number];

interface Scenario {
  id: string;
  label: string;
  open: Layer[];
  gets: string;
  safe: string;
}

/** Each answer restates a row of SECURITY.md; change them together. */
const SCENARIOS: Scenario[] = [
  {
    id: 'database',
    label: 'Stolen database',
    open: [],
    gets: 'Secret names, descriptions, labels, email addresses and the audit log, all in plain text. Login passwords are hashed, but a weak one could be guessed.',
    safe: 'Every secret value. The master key that opens the vault keys is not in the database or its backups.',
  },
  {
    id: 'token',
    label: 'Leaked CI token',
    open: ['value'],
    gets: 'Every value in the one environment the token was made for, until it expires or you revoke it. Each read is logged.',
    safe: 'Every other environment and vault. The token cannot change anything or read the keys.',
  },
  {
    id: 'server',
    label: 'Hacked server',
    open: ['server', 'vault', 'value'],
    gets: 'Everything. The API holds the master key in memory so that it can decrypt values for your team.',
    safe: 'Nothing. Rotate the keys, then change every credential you stored at its source.',
  },
];

const ROWS = [
  { name: 'DATABASE_URL', plain: 'postgres://app:demo@db', sealed: '9f3c a1e8 07bd 5c42 e6' },
  { name: 'STRIPE_KEY', plain: 'sk_test_example_only', sealed: '4be0 7d19 c3f2 88a6 1b' },
  { name: 'SMTP_PASSWORD', plain: 'not-a-real-password', sealed: 'd27a 03cc 5e91 b4f8 6d' },
];

const SealWindow = ({
  title,
  open,
  children,
}: {
  title: string;
  open: boolean;
  children: ReactNode;
}) => (
  <div className="seal win-border-raised" data-open={open}>
    <div className="seal-title">
      {open ? <LockOpen size={14} strokeWidth={2} /> : <Lock size={14} strokeWidth={2} />}
      <span>{title}</span>
      {open ? <LockOpen size={14} strokeWidth={2} /> : <Lock size={14} strokeWidth={2} />}
    </div>
    <div className="seal-body">{children}</div>
  </div>
);

/**
 * The encryption design as windows inside windows: a value sealed by its vault's key, sealed by
 * the server's master key. Picking a break-in shows which seals hold.
 */
export const SealedVault = () => {
  const [selected, setSelected] = useState(SCENARIOS[0]);
  const isOpen = (layer: Layer) => selected.open.includes(layer);

  return (
    <div className="mx-auto w-full max-w-[720px]">
      <fieldset>
        <legend className="mx-auto mb-3 text-center text-[16px] text-white">
          Pick what goes wrong, and see which seals hold.
        </legend>
        <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
          {SCENARIOS.map((scenario) => (
            <label key={scenario.id} className="scenario win-button">
              <input
                type="radio"
                name="scenario"
                value={scenario.id}
                checked={scenario.id === selected.id}
                onChange={() => setSelected(scenario)}
                className="sr-only"
              />
              {scenario.label}
            </label>
          ))}
        </div>
      </fieldset>

      {/* The two answers below say in words what this drawing shows */}
      <div aria-hidden="true" className="mt-3">
        <SealWindow title="Master key, held by your server" open={isOpen('server')}>
          <SealWindow title="Vault key, one per vault" open={isOpen('vault')}>
            <SealWindow title="Values in payments / production" open={isOpen('value')}>
              <div className="seal-values win-border-sunken bg-input font-mono text-[13px]">
                {ROWS.map((row) => (
                  <div key={row.name} className="seal-row">
                    <span className="truncate">{row.name}</span>
                    <span className="seal-value">
                      <span className="seal-cipher">{row.sealed}</span>
                      <span className="seal-plain">{row.plain}</span>
                    </span>
                  </div>
                ))}
              </div>
            </SealWindow>
          </SealWindow>
        </SealWindow>
      </div>

      <div aria-live="polite" className="mt-3 grid grid-cols-1 sm:grid-cols-2 gap-2">
        <div className="win-border-raised bg-background p-4">
          <h3 className="font-bold text-[15px] mb-1">They get</h3>
          <p>{selected.gets}</p>
        </div>
        <div className="win-border-raised bg-background p-4">
          <h3 className="font-bold text-[15px] mb-1">Still protected</h3>
          <p>{selected.safe}</p>
        </div>
      </div>
      <p className="mt-2 text-center text-[13px] text-white">Example names and values.</p>
    </div>
  );
};
