import type { CSSProperties, ReactNode } from 'react';
import { Lock, LockOpen } from 'lucide-react';

interface SealProps {
  title: ReactNode;
  open: boolean;
  /** 0 is the outermost. Seals open from the outside in and close from the inside out. */
  depth: number;
  className?: string;
  children: ReactNode;
}

/**
 * One layer of encryption, drawn as a window: whatever is inside it can only be read once it is
 * open. The state is in the padlock, the hatching and the colour, never in colour alone.
 */
export const Seal = ({ title, open, depth, className = '', children }: SealProps) => {
  const Icon = open ? LockOpen : Lock;
  return (
    <div
      className={`seal win-border-raised ${className}`}
      data-open={open}
      style={{ '--depth': depth } as CSSProperties}
    >
      <div className="seal-title">
        <Icon size={14} strokeWidth={2} className="shrink-0" aria-hidden="true" />
        <span className="min-w-0 truncate">{title}</span>
        <Icon size={14} strokeWidth={2} className="shrink-0" aria-hidden="true" />
      </div>
      <div className="seal-body">{children}</div>
    </div>
  );
};
