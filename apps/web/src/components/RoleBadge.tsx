import type { VaultRole } from '@/types/api';

interface RoleBadgeProps {
  role: VaultRole;
  size?: 'sm' | 'md';
}

const roleStyles: Record<VaultRole, { text: string; label: string }> = {
  owner: {
    text: 'text-info',
    label: 'Owner',
  },
  admin: {
    text: 'text-info',
    label: 'Admin',
  },
  developer: {
    text: 'text-success',
    label: 'Developer',
  },
  oncall: {
    text: 'text-warning',
    label: 'On-Call',
  },
  viewer: {
    text: 'text-muted-foreground',
    label: 'Viewer',
  },
};

export const RoleBadge = ({ role, size = 'md' }: RoleBadgeProps) => {
  const style = roleStyles[role] || roleStyles.viewer;

  return (
    <span
      className={`
        inline-block font-semibold 
        bg-input ${style.text}
        ${size === 'sm' ? 'text-win-small px-1 py-[1px]' : 'text-win-body px-2 py-[2px]'}
      `}
    >
      {style.label}
    </span>
  );
};
