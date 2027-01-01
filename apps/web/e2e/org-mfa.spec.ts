import AxeBuilder from '@axe-core/playwright';
import { createHmac } from 'node:crypto';
import { expect, test, type Page } from '@playwright/test';
import { inviteLink, login, openVault, PASSWORD, registerAndVerify, unique } from './helpers';

/** The code an authenticator app shows now (RFC 6238). */
function totp(secret: string): string {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';
  const bits = [...secret].map((c) => alphabet.indexOf(c).toString(2).padStart(5, '0')).join('');
  const key = Buffer.from((bits.match(/.{8}/g) ?? []).map((byte) => parseInt(byte, 2)));
  const counter = Buffer.alloc(8);
  counter.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30_000)));
  const mac = createHmac('sha1', key).update(counter).digest();
  const value = mac.readUInt32BE(mac[mac.length - 1] & 15) & 0x7fffffff;
  return String(value % 1_000_000).padStart(6, '0');
}

/** Failed resource loads the flow provokes on purpose are not script errors. */
function watchErrors(page: Page) {
  const errors: string[] = [];
  page.on('pageerror', (error) => errors.push(error.message));
  page.on('console', (message) => {
    if (message.type() === 'error' && !/Failed to load resource/.test(message.text()))
      errors.push(message.text());
  });
  return errors;
}

async function checkAt(page: Page, name: string) {
  for (const width of [375, 768, 1280]) {
    await page.setViewportSize({ width, height: 900 });
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - window.innerWidth,
    );
    expect(overflow, `${name} is wider than ${width}px`).toBeLessThanOrEqual(0);
    await page.screenshot({
      path: test.info().outputPath(`${name}-${width}.png`),
      fullPage: true,
      animations: 'disabled',
    });
  }
  const { violations } = await new AxeBuilder({ page })
    .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
    .analyze();
  expect(violations.map((v) => `${name}: ${v.id} ${v.nodes[0]?.target}`)).toEqual([]);
}

/** Starts on Settings and leaves two-factor login on. */
async function turnOnTwoFactor(page: Page) {
  await page.getByRole('button', { name: 'Turn On Two-Factor Login' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Current Password:').fill(PASSWORD);
  await dialog.getByRole('button', { name: 'Continue' }).click();
  const secret = (await dialog.locator('code').innerText()).replace(/\s/g, '');
  await dialog.getByLabel('Code from your app:').fill(totp(secret));
  await dialog.getByRole('button', { name: 'Turn On' }).click();
  await dialog.getByLabel('I saved them somewhere safe').check();
  await dialog.getByRole('button', { name: 'Done' }).click();
  await expect(page.getByRole('button', { name: 'Turn Off' })).toBeVisible();
}

/** Client-side navigation: a full page load would drop the in-memory session. */
const goTo = (page: Page, name: string) => page.getByRole('link', { name }).first().click();

async function createVault(page: Page, name: string) {
  await goTo(page, 'Vaults');
  await expect(page.getByRole('heading', { name: 'Vaults', level: 1 })).toBeVisible();
  await page.getByRole('button', { name: /New Vault/ }).click();
  await page.getByPlaceholder('e.g., production-secrets').fill(name);
  await page.getByRole('button', { name: 'Create', exact: true }).click();
  await expect(page.getByRole('link', { name, exact: true }).first()).toBeVisible();
}

test('a team requires two-factor login: refused, blocked, enrolled, open again', async ({
  browser,
}) => {
  const ownerEmail = `${unique('mfa-owner')}@example.test`;
  const memberEmail = `${unique('mfa-member')}@example.test`;
  const lockedVault = unique('locked-vault');
  const ownVault = unique('own-vault');

  const ownerContext = await browser.newContext();
  const memberContext = await browser.newContext();
  const owner = await ownerContext.newPage();
  const member = await memberContext.newPage();
  const errors = [watchErrors(owner), watchErrors(member)];

  await registerAndVerify(owner, 'Olive Owner', ownerEmail);
  await login(owner, ownerEmail);
  await createVault(owner, lockedVault);

  await registerAndVerify(member, 'Mo Member', memberEmail);
  await login(member, memberEmail);
  await createVault(member, ownVault);

  await goTo(owner, 'Settings');
  await owner.getByRole('button', { name: 'Invite' }).first().click();
  await owner.getByLabel('Email:').fill(memberEmail);
  await owner.getByLabel('Organization role:').selectOption('admin');
  await owner.getByRole('button', { name: 'Send Invitation' }).click();
  await expect(owner.getByText('Invitation sent', { exact: true })).toBeVisible();

  await member.goto(await inviteLink(memberEmail));
  await member.getByRole('button', { name: /Accept|Join/ }).click();
  await expect(member.getByRole('heading', { name: 'Dashboard', exact: true })).toBeVisible();

  // Without two-factor login the owner cannot turn the requirement on
  await goTo(owner, 'Organization');
  const setting = owner.getByRole('checkbox', { name: /Require two-factor login/ });
  await expect(setting).toBeDisabled();
  await expect(setting).not.toBeChecked();
  await expect(setting).toHaveAccessibleDescription(/your own account first/);
  const teamName = (await setting.locator('..').innerText()).replace(/^.*everyone in /s, '').trim();
  await checkAt(owner, 'setting-disabled');

  await goTo(owner, 'Settings');
  await turnOnTwoFactor(owner);
  await goTo(owner, 'Organization');
  await expect(setting).toBeEnabled();

  // Keyboard: Space asks first, Escape cancels, focus returns to the checkbox
  await setting.focus();
  await owner.keyboard.press('Space');
  await expect(owner.getByRole('dialog')).toBeVisible();
  await checkAt(owner, 'setting-confirm');
  await owner.keyboard.press('Escape');
  await expect(owner.getByRole('dialog')).toHaveCount(0);
  await expect(setting).toBeFocused();
  await expect(setting).not.toBeChecked();

  await owner.keyboard.press('Space');
  await owner.getByRole('button', { name: 'Require It' }).click();
  await expect(owner.getByText('Two-factor login required', { exact: true })).toBeVisible();
  await expect(setting).toBeChecked();
  await expect(setting).toBeFocused();
  await checkAt(owner, 'setting-on');

  // The member is told which team and what to do; their own team still works
  await member.reload();
  await goTo(member, 'Vaults');
  const switcher = member.getByLabel('Organization:');
  const lockedId = await switcher.locator('option', { hasText: teamName }).getAttribute('value');
  const ownId = await switcher
    .locator('option')
    .filter({ hasNotText: teamName })
    .getAttribute('value');
  await expect(member.getByRole('link', { name: ownVault, exact: true }).first()).toBeVisible();

  await switcher.focus();
  await switcher.selectOption(lockedId!);
  const blocked = member.getByRole('heading', { name: `${teamName} requires two-factor login` });
  await expect(blocked).toBeVisible();
  await expect(switcher).toBeFocused();
  await expect(member.getByRole('link', { name: lockedVault })).toHaveCount(0);
  await checkAt(member, 'blocked');

  await switcher.selectOption(ownId!);
  await expect(member.getByRole('link', { name: ownVault, exact: true }).first()).toBeVisible();
  await switcher.selectOption(lockedId!);
  await expect(blocked).toBeVisible();

  // Set it up from the blocked view, by keyboard
  await member.getByRole('link', { name: 'Set Up Two-Factor Login' }).focus();
  await member.keyboard.press('Enter');
  await turnOnTwoFactor(member);

  await goTo(member, 'Vaults');
  await openVault(member, lockedVault);
  await expect(blocked).toHaveCount(0);
  await goTo(member, 'Vaults');
  await switcher.selectOption(ownId!);
  await expect(member.getByRole('link', { name: ownVault, exact: true }).first()).toBeVisible();

  expect(errors.flat()).toEqual([]);

  // Last, because every account costs one of the few registrations the API allows an hour:
  // a logout the server refuses does not look like a logout
  await owner.route('**/api/auth/logout', (route) =>
    route.fulfill({
      status: 503,
      contentType: 'application/json',
      body: JSON.stringify({
        error: 'audit_unavailable',
        message: 'This could not be recorded in the audit log, so it was not done.',
      }),
    }),
  );
  const organization = owner.getByRole('heading', { name: 'Organization', level: 1 });
  await owner.setViewportSize({ width: 1280, height: 900 });
  await owner.getByRole('button', { name: 'Logout' }).click();
  await expect(owner.getByText('Could not log out', { exact: true })).toBeVisible();
  await expect(organization).toBeVisible();
  // The session is still there after a full reload
  await owner.reload();
  await expect(organization).toBeVisible();
  await owner.unroute('**/api/auth/logout');
  await owner.getByRole('button', { name: 'Logout' }).click();
  await expect(owner.getByRole('button', { name: 'Login' })).toBeVisible();

  await ownerContext.close();
  await memberContext.close();
});
