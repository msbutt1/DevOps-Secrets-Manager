import type { ReactNode } from 'react';
import { Seal } from '@/components/Seal';

/** Signed-out pages sit inside the two seals that protect what is behind them. */
export const SignedOutFrame = ({ children }: { children: ReactNode }) => (
  <main className="min-h-dvh bg-desktop flex items-center justify-center p-4">
    <Seal
      title="Master key, held by this server"
      open={false}
      depth={0}
      className="w-full max-w-[480px]"
    >
      <Seal title="Vault keys, one per vault" open={false} depth={1}>
        {children}
      </Seal>
    </Seal>
  </main>
);
