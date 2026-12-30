import AxeBuilder from '@axe-core/playwright';
import { createHmac } from 'node:crypto';
import { expect, test, type Page } from '@playwright/test';
import { login, PASSWORD, registerAndVerify, unique } from './helpers';

/** The code an authenticator app shows `ahead` steps of 30 seconds from now (RFC 6238). */
function totp(secret: string, ahead = 0): string {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';
  const bits = [...secret].map((c) => alphabet.indexOf(c).toString(2).padStart(5, '0')).join('');
  const key = Buffer.from((bits.match(/.{8}/g) ?? []).map((byte) => parseInt(byte, 2)));
  const counter = Buffer.alloc(8);
  counter.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30_000) + ahead));
  const mac = createHmac('sha1', key).update(counter).digest();
  const value = mac.readUInt32BE(mac[mac.length - 1] & 15) & 0x7fffffff;
  return String(value % 1_000_000).padStart(6, '0');
}

async function checkAt(page: Page, name: string) {
  for (const width of [375, 768, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - window.innerWidth,
    );
    expect(overflow, `${name} is wider than ${width}px`).toBeLessThanOrEqual(0);
    await page.screenshot({ path: test.info().outputPath(`${name}-${width}.png`) });
  }
  const { violations } = await new AxeBuilder({ page })
    .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
    .analyze();
  expect(violations.map((v) => `${name}: ${v.id} ${v.nodes[0]?.target}`)).toEqual([]);
}

async function startLogin(page: Page, email: string) {
  await page.goto('/login');
  await page.locator('#email').fill(email);
  await page.locator('#password').fill(PASSWORD);
  await page.getByRole('button', { name: 'Login' }).click();
  await expect(page.getByLabel(/code/i)).toBeFocused();
}

const signedIn = (page: Page) => page.getByRole('heading', { name: 'Dashboard', exact: true });

test('two-factor login: turn on, sign in with each kind of code, turn off', async ({ page }) => {
  const email = `${unique('mfa')}@example.test`;
  await registerAndVerify(page, 'Mia Factor', email);
  await login(page, email);

  // Turn it on
  await page.goto('/settings');
  await page.getByRole('button', { name: 'Turn On Two-Factor Login' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Current Password:').fill(PASSWORD);
  await dialog.getByRole('button', { name: 'Continue' }).click();
  const secret = (await dialog.locator('code').innerText()).replace(/\s/g, '');
  await checkAt(page, 'setup');
  await dialog.getByLabel('Code from your app:').fill('000000');
  await page.keyboard.press('Enter');
  await expect(dialog.getByRole('alert')).toContainText('code is wrong');
  await expect(dialog.getByLabel('Code from your app:')).toBeFocused();
  await dialog.getByLabel('Code from your app:').fill(totp(secret));
  await dialog.getByRole('button', { name: 'Turn On' }).click();

  // The recovery codes cannot be dismissed before they are confirmed as saved
  const shown = dialog.getByRole('list', { name: 'Recovery codes' }).locator('li');
  await expect(shown).toHaveCount(10);
  const codes = await shown.allInnerTexts();
  await checkAt(page, 'recovery-codes');
  await page.keyboard.press('Escape');
  await expect(dialog).toBeVisible();
  await dialog.getByLabel('I saved them somewhere safe').check();
  await dialog.getByRole('button', { name: 'Done' }).click();
  await expect(page.getByRole('button', { name: 'Turn Off' })).toBeVisible();

  // The password alone no longer signs in; a code does, and a recovery code does once
  await page.context().clearCookies();
  await startLogin(page, email);
  await checkAt(page, 'login-code');
  await page.getByLabel(/code/i).fill(totp(secret, 1));
  await page.keyboard.press('Enter');
  await expect(signedIn(page)).toBeVisible();

  await page.context().clearCookies();
  await startLogin(page, email);
  await page.getByLabel(/code/i).fill(codes[0].toLowerCase());
  await page.keyboard.press('Enter');
  await expect(signedIn(page)).toBeVisible();

  await page.context().clearCookies();
  await startLogin(page, email);
  await page.getByLabel(/code/i).fill(codes[0]);
  await page.keyboard.press('Enter');
  await expect(page.getByRole('alert')).toContainText('already been used');
  await page.getByLabel(/code/i).fill(codes[1]);
  await page.keyboard.press('Enter');
  await expect(signedIn(page)).toBeVisible();

  // Turn it off
  await page.goto('/settings');
  await page.getByRole('button', { name: 'Turn Off' }).click();
  await dialog.getByLabel('Current Password:').fill(PASSWORD);
  await dialog.getByLabel('Code or recovery code:').fill(codes[2]);
  await dialog.getByRole('button', { name: 'Turn Off' }).click();
  await expect(page.getByRole('button', { name: 'Turn On Two-Factor Login' })).toBeVisible();
  await page.context().clearCookies();
  await login(page, email);
});
