import AxeBuilder from '@axe-core/playwright'
import { expect, test } from '@playwright/test'
import { atPath, expectFreshLoginForm, signInAs, signInAndConnect, signOutEverywhere } from './helpers'

test.afterEach(async ({ page }) => {
  await signOutEverywhere(page)
})

test('alice signs in through Authentik and lands in her mail', async ({ page }) => {
  await signInAndConnect(page, 'alice')
  await expect(page.getByRole('button', { name: 'Account menu for Alice Example' })).toBeVisible()
  await expect(page.getByRole('navigation', { name: 'Folders' }).getByRole('button', { name: /INBOX/ })).toBeVisible()
  await expect(page.getByText('Sample data')).toHaveCount(0) // this is her mail, not the preview

  await page.getByRole('button', { name: 'Account menu for Alice Example' }).click()
  await expect(page.getByText('alice@franking.test')).toBeVisible()
  await expect(page.getByText('User', { exact: true })).toBeVisible()
  await expect(page.getByText('Administrator', { exact: true })).toHaveCount(0)
})

test('the session survives a reload and is invisible to scripts', async ({ page, context }) => {
  await signInAndConnect(page, 'alice')
  await page.reload()
  await expect(page.getByRole('button', { name: 'Account menu for Alice Example' })).toBeVisible()

  expect(await page.evaluate(() => document.cookie)).not.toContain('frk_session')
  const cookie = (await context.cookies()).find((c) => c.name === 'frk_session')
  expect(cookie?.httpOnly).toBe(true)
  expect(cookie?.sameSite).toBe('Lax')
  expect(await page.evaluate(() => JSON.stringify(localStorage) + JSON.stringify(sessionStorage))).not.toMatch(/eyJ|token/i)
})

test('bob is an administrator', async ({ page }) => {
  await signInAndConnect(page, 'bob')
  await page.getByRole('button', { name: 'Account menu for Bob Example' }).click()
  await expect(page.getByText('Administrator', { exact: true })).toBeVisible()
})

test('carol belongs to no group and gets the explanation page, not the app', async ({ page }) => {
  await signInAs(page, 'carol')
  await page.waitForURL(atPath('/denied'))
  await expect(page.getByRole('heading', { name: "Your account isn't allowed to use this app" })).toBeVisible()
  await expect(page.getByText('mail-users')).toBeVisible()
  // She cannot get in by going to the app directly either.
  const me = await page.request.get('/api/v1/me')
  expect(me.status()).toBe(401)
  // The page itself is accessible.
  const { violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag22aa']).analyze()
  expect(violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => v.id)).toEqual([])
})

test('"Use a different account" really signs out of Authentik', async ({ page }) => {
  await signInAs(page, 'carol')
  await page.waitForURL(atPath('/denied'))
  await page.getByRole('button', { name: 'Use a different account' }).click()
  await expectFreshLoginForm(page) // not silently signed in as carol again
  expect((await page.request.get('/api/v1/me')).status()).toBe(401)
})

test('signing out ends the session here and at Authentik', async ({ page }) => {
  await signInAndConnect(page, 'alice')
  await page.getByRole('button', { name: 'Account menu for Alice Example' }).click()
  await page.getByRole('button', { name: 'Sign out' }).click()
  await expectFreshLoginForm(page) // asked who you are again: the IdP session is gone too
  expect((await page.request.get('/api/v1/me')).status()).toBe(401)
})

test('the failure, unreachable and slow-down pages are accessible', async ({ page }) => {
  for (const path of ['/signin-failed', '/unreachable', '/slow-down']) {
    await page.goto(path)
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
    const { violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag22aa']).analyze()
    expect(violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `${path}: ${v.id}`)).toEqual([])
  }
})

test('a sign-in that fails shows the generic page and nothing about why', async ({ page }) => {
  // A callback without a login attempt behind it, as when someone bookmarks the callback URL.
  await page.goto('/auth/callback?code=forged&state=forged')
  await page.waitForURL(atPath('/signin-failed'))
  await expect(page.getByRole('heading', { name: 'Sign-in did not complete' })).toBeVisible()
  expect(await page.content()).not.toMatch(/state_mismatch|login_state|forged/)
})
