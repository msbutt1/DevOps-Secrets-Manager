import { useLayoutEffect, useRef } from 'react';
import { useMatch, useNavigate } from 'react-router-dom';
import { useCurrentOrganization } from '@/contexts/OrganizationContext';

/** Title-bar selector for people who belong to more than one organization. */
export const OrganizationSwitcher = ({ fullWidth = false }: { fullWidth?: boolean }) => {
  const { organizations, currentOrganization, setCurrentOrganizationId, takeSwitcherFocus } =
    useCurrentOrganization();
  const select = useRef<HTMLSelectElement>(null);
  const navigate = useNavigate();
  const vaultRoute = useMatch('/vaults/:id/*');

  useLayoutEffect(() => {
    if (select.current && takeSwitcherFocus()) select.current.focus();
  }, [currentOrganization?.id, takeSwitcherFocus]);

  if (organizations.length < 2 || !currentOrganization) return null;

  return (
    <div className={`flex min-w-0 items-center gap-1 ${fullWidth ? 'w-full sm:w-auto' : ''}`}>
      <label htmlFor="organization-switcher" className="sr-only">
        Organization:
      </label>
      <select
        ref={select}
        id="organization-switcher"
        className={`win-input !py-0 text-win-small min-w-0 ${fullWidth ? 'w-full sm:max-w-[220px]' : 'max-w-[220px]'}`}
        value={currentOrganization.id}
        onChange={(event) => {
          setCurrentOrganizationId(event.target.value, document.activeElement === event.target);
          if (vaultRoute) navigate('/vaults');
        }}
      >
        {organizations.map((org) => (
          <option key={org.id} value={org.id}>
            {org.name}
          </option>
        ))}
      </select>
    </div>
  );
};
