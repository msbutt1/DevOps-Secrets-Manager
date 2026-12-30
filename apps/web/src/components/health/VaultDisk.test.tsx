import { fireEvent, render, screen } from '@testing-library/react';
import type { HealthMapSecret } from '@/types/api';
import { VaultDisk } from './VaultDisk';

const environments = [
  { id: 'dev', name: 'development' },
  { id: 'prod', name: 'production' },
];
const secret = (environmentId: string, keyName: string) =>
  ({
    secretId: `${environmentId}-${keyName}`,
    keyName,
    environmentId,
    state: 'none',
    expiresAt: null,
    rotationDueAt: null,
  }) as HealthMapSecret;

const SECRETS = [secret('dev', 'B_KEY'), secret('dev', 'A_KEY'), secret('prod', 'A_KEY')];

function show(over: Partial<Parameters<typeof VaultDisk>[0]> = {}) {
  const onOpen = vi.fn();
  const onAdd = vi.fn();
  render(
    <VaultDisk
      environments={environments}
      secrets={SECRETS}
      activeEnvironment="development"
      onOpen={onOpen}
      onAdd={onAdd}
      {...over}
    />,
  );
  return { onOpen, onAdd };
}

describe('VaultDisk', () => {
  it('lines keys up by name and counts the ones missing somewhere', () => {
    show();
    expect(screen.getAllByRole('button').map((el) => el.getAttribute('aria-label'))).toEqual([
      expect.stringMatching(/^A_KEY in development/),
      expect.stringMatching(/^B_KEY in development/),
      expect.stringMatching(/^A_KEY in production/),
      'B_KEY is not in production. Select to add it',
    ]);
    expect(screen.getByText(/1 of 2 keys is missing/)).toBeInTheDocument();
  });

  it('opens a secret and offers to add a missing one', () => {
    const { onOpen, onAdd } = show();
    fireEvent.click(screen.getByRole('button', { name: /^A_KEY in production/ }));
    expect(onOpen).toHaveBeenCalledWith('production', 'A_KEY');
    fireEvent.click(screen.getByRole('button', { name: /^B_KEY is not in production/ }));
    expect(onAdd).toHaveBeenCalledWith('production', 'B_KEY');
  });

  it('does not offer to add for people who cannot', () => {
    show({ onAdd: undefined });
    expect(screen.getByRole('button', { name: 'B_KEY is not in production' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });

  it('has one tab stop, moved by the arrow keys', () => {
    show();
    const cells = screen.getAllByRole('button');
    const stops = () => cells.filter((el) => el.tabIndex === 0);
    expect(stops()).toEqual([cells[0]]);
    cells[0].focus();
    fireEvent.keyDown(cells[0], { key: 'ArrowDown' });
    expect(cells[2]).toHaveFocus();
    fireEvent.keyDown(cells[2], { key: 'End' });
    expect(cells[3]).toHaveFocus();
    fireEvent.keyDown(cells[3], { key: 'ArrowRight' });
    expect(cells[3]).toHaveFocus();
    expect(stops()).toEqual([cells[3]]);
  });

  it('draws nothing for an empty vault', () => {
    show({ secrets: [] });
    expect(screen.queryByRole('group')).not.toBeInTheDocument();
  });
});
