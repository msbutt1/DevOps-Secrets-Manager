import { ApiRequestError } from '@/lib/api-client';

const origin = window.location.origin;
const chrome = `TypeError: canary at ${origin}
    at wE (${origin}/assets/index-Ab1_xyz9.js:1:200)
    at async Object.onClick (${origin}/assets/index-Ab1_xyz9.js:2:30)
    at ${origin}/assets/VaultPage-CNotNXLM.js:3:4
    at evil (https://canary.example/assets/a.js:1:1)
    at inject (chrome-extension://canary/a.js:1:1)`;
const firefox = `wE@${origin}/assets/index-Ab1_xyz9.js:1:200\n@${origin}/assets/VaultPage-CNotNXLM.js:3:4\n`;

const withStack = (error: Error, stack: string) => Object.assign(error, { stack });

describe('report-error', () => {
  let post: ReturnType<typeof vi.fn>;
  let lib: typeof import('./report-error');

  beforeEach(async () => {
    vi.resetModules();
    lib = await import('./report-error');
    post = vi.fn().mockResolvedValue(new Response(null, { status: 204 }));
    vi.stubGlobal('fetch', post);
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    window.history.replaceState(null, '', '/');
  });

  it('reads positions in its own scripts from Chrome and Firefox stacks', () => {
    expect(lib.framesOf(chrome)).toEqual([
      { file: '/assets/index-Ab1_xyz9.js', line: 1, column: 200 },
      { file: '/assets/index-Ab1_xyz9.js', line: 2, column: 30 },
      { file: '/assets/VaultPage-CNotNXLM.js', line: 3, column: 4 },
    ]);
    expect(lib.framesOf(firefox)).toEqual([
      { file: '/assets/index-Ab1_xyz9.js', line: 1, column: 200 },
      { file: '/assets/VaultPage-CNotNXLM.js', line: 3, column: 4 },
    ]);
    expect(lib.framesOf(undefined)).toEqual([]);
  });

  it('names pages by route, and never repeats an unknown path', () => {
    expect(lib.pageOf('/vaults/3f2a/access')).toBe('/vaults/:id/access');
    expect(lib.pageOf('/vaults/')).toBe('/vaults');
    expect(lib.pageOf('/')).toBe('/');
    expect(lib.pageOf('/canary')).toBe('/unknown');
    expect(lib.pageOf('/vaults/a/canary')).toBe('/unknown');
  });

  it('sends the type, page and positions, but no message or address', () => {
    window.history.replaceState(null, '', '/vaults/canary-id?env=canary#canary');
    lib.reportError(withStack(new TypeError('canary value'), chrome));
    expect(post).toHaveBeenCalledTimes(1);
    const [url, init] = post.mock.calls[0];
    expect(url).toBe('/api/client-errors');
    expect(init.credentials).toBe('omit');
    expect(init.body).not.toContain('canary');
    expect(JSON.parse(init.body)).toMatchObject({ name: 'TypeError', page: '/vaults/:id' });
  });

  it('sends nothing from the demo', async () => {
    vi.resetModules();
    vi.doMock('@/lib/site', () => ({ DEMO_MODE: true }));
    (await import('./report-error')).reportError(new Error('in the demo'));
    vi.doUnmock('@/lib/site');
    expect(post).not.toHaveBeenCalled();
  });

  it('does not repeat a made-up error name', () => {
    lib.reportError(Object.assign(new Error('x'), { name: 'Canary' }));
    expect(JSON.parse(post.mock.calls[0][1].body).name).toBe('Error');
  });

  it('reports an error once and stops after five', () => {
    const error = new Error('again');
    lib.reportError(error);
    lib.reportError(error);
    expect(post).toHaveBeenCalledTimes(1);
    for (let i = 0; i < 10; i++) lib.reportError(new Error(String(i)));
    expect(post).toHaveBeenCalledTimes(5);
  });

  it('leaves out API answers, cancelled requests and pages from an old version', async () => {
    // The class reportError compares with is the one from its own module graph
    const { ApiRequestError: Current } = await import('@/lib/api-client');
    expect(Current).not.toBe(ApiRequestError);
    lib.reportError(new Current('no', 'forbidden', 403));
    lib.reportError(Object.assign(new Error('x'), { name: 'AbortError' }));
    lib.reportError(new TypeError('Failed to fetch dynamically imported module: /assets/a.js'));
    lib.reportError('a string');
    expect(post).not.toHaveBeenCalled();
  });
});
