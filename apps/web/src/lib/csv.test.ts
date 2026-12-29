import { describe, expect, it } from 'vitest';
import { csvCell } from './csv';

describe('csvCell', () => {
  it.each(['=', '+', '-', '@', '\t', '\r'])('neutralises a cell starting with %j', (start) => {
    expect(csvCell(`${start}cmd`)).toBe(`'${start}cmd`);
    expect(csvCell(start)).toBe(`'${start}`);
  });

  it('doubles every quote, also after the apostrophe', () => {
    expect(csvCell('say "hi"')).toBe('say ""hi""');
    expect(csvCell('=HYPERLINK("http://evil.test","x")')).toBe(
      '\'=HYPERLINK(""http://evil.test"",""x"")',
    );
    expect(csvCell('""')).toBe('""""');
  });

  it.each([
    '',
    'payments',
    'a=b',
    'user@example.test',
    'blue-green',
    '1+1',
    'line\none',
    'é ü 秘密',
  ])('leaves %j untouched', (text) => {
    expect(csvCell(text)).toBe(text);
  });

  it('turns other values into text first', () => {
    expect(csvCell(42)).toBe('42');
    expect(csvCell(null)).toBe('null');
    expect(csvCell(-1)).toBe("'-1");
  });
});
