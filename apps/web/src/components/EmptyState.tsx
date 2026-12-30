import { ReactNode } from 'react';
import { Button } from '@/components/win95';
import { Inbox, Database, Key, Users, FileText, Layers } from 'lucide-react';

interface EmptyStateProps {
  type: 'vaults' | 'environments' | 'secrets' | 'members' | 'audit' | 'generic';
  title?: string;
  message?: string;
  actionLabel?: string;
  onAction?: () => void;
  children?: ReactNode;
}

const defaultContent: Record<string, { title: string; message?: string; Icon: typeof Inbox }> = {
  vaults: {
    title: 'No vaults you can access',
    message: 'Ask an organization administrator for access to a vault.',
    Icon: Database,
  },
  environments: {
    title: 'No Environments',
    message: 'Add an environment, such as dev or prod, to store secrets in this vault.',
    Icon: Layers,
  },
  secrets: {
    title: 'No Secrets',
    message: 'There are no secrets stored in this environment.',
    Icon: Key,
  },
  members: {
    title: 'No Members',
    message: 'No members have been added to this vault yet.',
    Icon: Users,
  },
  audit: {
    title: 'No Audit Events',
    message: 'No audit events match the selected filters.',
    Icon: FileText,
  },
  generic: {
    title: 'No Results',
    Icon: Inbox,
  },
};

export const EmptyState = ({
  type,
  title,
  message,
  actionLabel,
  onAction,
  children,
}: EmptyStateProps) => {
  const content = defaultContent[type] || defaultContent.generic;
  const Icon = content.Icon;

  return (
    <div className="win-border-sunken bg-input p-8 text-center">
      <Icon size={32} className="mx-auto text-muted-foreground mb-2" strokeWidth={1} />
      <h3 className="text-win-section font-semibold mb-1">{title || content.title}</h3>
      {(message ?? content.message) && (
        <p className="text-win-body text-muted-foreground mb-4 max-w-md mx-auto">
          {message ?? content.message}
        </p>
      )}
      {actionLabel && onAction && <Button onClick={onAction}>{actionLabel}</Button>}
      {children}
    </div>
  );
};
