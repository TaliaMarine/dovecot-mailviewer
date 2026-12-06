import { expect, type Page } from '@playwright/test'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const here = dirname(fileURLToPath(import.meta.url))

// Passwords for the dev users are generated per checkout into deploy/dev/.env (gitignored).
export const env: Record<string, string> = Object.fromEntries(
  readFileSync(join(here, '../../../deploy/dev/.env'), 'utf8')
    .split('\n')
    .filter((l) => l && !l.startsWith('#') && l.includes('='))
    .map((l) => [l.slice(0, l.indexOf('=')), l.slice(l.indexOf('=') + 1)]),
)

// Where the app is reached. By default the Vite dev server (which proxies to the backend); with FRK_E2E_ORIGIN, a
// running server that has the web app built in (`task e2e:embedded`).
export const ORIGIN = process.env.FRK_E2E_ORIGIN ?? 'http://localhost:5173'
export const HOST = new URL(ORIGIN).host

/** For page.waitForURL: this app's page at `path`, whatever its query string. */
export const atPath = (path: string) => (u: URL) => u.origin === ORIGIN && (u.pathname === path || u.pathname.startsWith(path + '/'))

/**
 * Fills in Authentik's login page like a person: its fields are web components that only register typed input,
 * and a value set programmatically followed by Enter submits before the component has noticed it.
 */
export async function authentikLogin(page: Page, user: string) {
  const uid = page.locator('input[name="uidField"]')
  await uid.click()
  await uid.pressSequentially(user)
  await page.locator('button[type="submit"]').click()
  const pw = page.locator('input[name="password"]')
  await pw.waitFor()
  await pw.click()
  await pw.pressSequentially(env[`DEV_LOGIN_${user.toUpperCase()}`]!)
  await page.locator('button[type="submit"]').click()
}

export async function signInAs(page: Page, user: string) {
  await page.goto('/m')
  await page.waitForURL(/localhost:9000/)
  await authentikLogin(page, user)
}

/** The CSRF token of the signed-in session. */
export async function csrf(page: Page): Promise<string> {
  const me = await page.request.get('/api/v1/me')
  return ((await me.json()) as { csrf_token: string }).csrf_token
}

/** Forgets the stored mailbox, so the next page load starts at "connect your mailbox". */
export async function disconnect(page: Page) {
  const res = await page.request.delete('/api/v1/connection', { headers: { Origin: ORIGIN, 'X-CSRF-Token': await csrf(page) } })
  expect([204, 200]).toContain(res.status())
}

/**
 * Signs in, and connects the user's Dovecot mailbox if the app asks for it (a fresh account does). It waits for
 * what the page actually shows, not for a URL: the callback lands on /m for a moment before the app decides
 * whether to send the person to connect their mailbox.
 */
export async function signInAndConnect(page: Page, user: string) {
  await signInAs(page, user)
  const form = page.getByLabel('Mailbox login', { exact: true })
  const messages = page.getByRole('region', { name: 'Messages' }) // present at every width, unlike the folder list
  await expect(form.or(messages)).toBeVisible({ timeout: 30_000 })
  if (await form.isVisible()) await fillConnect(page, user)
  await expect(messages).toBeVisible({ timeout: 30_000 })
}

export async function fillConnect(page: Page, user: string, password = env[`DEV_IMAP_${user.toUpperCase()}`]!) {
  await page.getByLabel('Mailbox login', { exact: true }).fill(`${user}@franking.test`)
  await page.getByLabel('Mailbox password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Connect mailbox' }).click()
}

/** The end-of-test clean-up: end the app session and the Authentik one, so nobody stays signed in. */
export async function signOutEverywhere(page: Page) {
  const res = await page.request.post('/auth/logout', { headers: { Origin: ORIGIN } })
  const { end_session_url } = (await res.json()) as { end_session_url: string }
  if (end_session_url) await page.goto(end_session_url).catch(() => {})
}

/** Waits for the sign-out chain to arrive at a fresh Authentik login form (no SSO session left). */
export async function expectFreshLoginForm(page: Page) {
  await page.waitForURL(/localhost:9000\/if\/flow\/default-authentication-flow/, { timeout: 30_000 })
  await expect(page.locator('input[name="uidField"]')).toBeVisible({ timeout: 20_000 })
  await expect(page.locator('input[name="uidField"]')).toHaveValue('')
}
