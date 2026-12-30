import { fireEvent, render, screen } from '@testing-library/react';
import { reportError } from '@/lib/report-error';
import { CrashScreen } from './CrashScreen';

vi.mock('@/lib/report-error', async (original) => ({
  ...(await original<typeof import('@/lib/report-error')>()),
  reportError: vi.fn(),
}));

const Broken = ({ error }: { error: unknown }) => {
  throw error;
};

describe('CrashScreen', () => {
  beforeEach(() => vi.spyOn(console, 'error').mockImplementation(() => {}));
  afterEach(() => vi.restoreAllMocks());

  it('shows the app while it works', () => {
    render(<CrashScreen>fine</CrashScreen>);
    expect(screen.getByText('fine')).toBeInTheDocument();
  });

  it('replaces a crashed app, reports it and offers a reload', () => {
    const reload = vi.fn();
    const error = new Error('the value was hunter2');
    render(
      <CrashScreen reload={reload}>
        <Broken error={error} />
      </CrashScreen>,
    );
    expect(screen.getByRole('alert')).toHaveTextContent('This page stopped working');
    expect(screen.getByRole('alert')).not.toHaveTextContent('hunter2');
    expect(reportError).toHaveBeenCalledWith(error);
    fireEvent.click(screen.getByRole('button', { name: 'Reload' }));
    expect(reload).toHaveBeenCalled();
    expect(screen.getByRole('link', { name: 'Go to Dashboard' })).toHaveAttribute('href', '/');
  });

  it('explains a page that an update removed', () => {
    render(
      <CrashScreen>
        <Broken
          error={new TypeError('Failed to fetch dynamically imported module: /assets/a.js')}
        />
      </CrashScreen>,
    );
    expect(screen.getByRole('alert')).toHaveTextContent('could not be loaded');
  });
});
