import type { CSSProperties } from 'react';
import type { LucideIcon } from 'lucide-react';
import { X } from 'lucide-react';

interface DialogTitleProps {
  /** Point the dialog's aria-labelledby here */
  id: string;
  icon: LucideIcon;
  title: string;
  onClose: () => void;
  /** While something runs that closing would not stop */
  closeDisabled?: boolean;
  className?: string;
  style?: CSSProperties;
}

/** The title bar every dialog shares. It always has the same close button. */
export const DialogTitle = ({
  id,
  icon: Icon,
  title,
  onClose,
  closeDisabled = false,
  className = '',
  style,
}: DialogTitleProps) => (
  <div className={`win-title-bar gap-2 ${className}`} style={style}>
    <div className="flex min-w-0 items-center gap-2">
      <Icon size={14} strokeWidth={1.5} className="shrink-0" aria-hidden="true" />
      <h2 id={id} className="truncate">
        {title}
      </h2>
    </div>
    {/* Not a tab stop: Escape and the dialog's own Close or Cancel do the same */}
    <button
      type="button"
      tabIndex={-1}
      onClick={onClose}
      disabled={closeDisabled}
      className="win-title-close"
      aria-label="Close window"
    >
      <X size={12} strokeWidth={2.5} aria-hidden="true" />
    </button>
  </div>
);
