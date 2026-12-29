/**
 * Escapes a value for a quoted CSV cell. A leading =, +, -, @, tab or return would make a
 * spreadsheet run the cell as a formula, and names in the audit log are chosen by users, so
 * those get an apostrophe in front.
 */
export function csvCell(value: unknown): string {
  const text = String(value);
  return (/^[=+\-@\t\r]/.test(text) ? `'${text}` : text).replace(/"/g, '""');
}
