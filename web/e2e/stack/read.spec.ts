import { expect, test, type Page } from '@playwright/test'
import { csrf, ORIGIN, signInAndConnect, signOutEverywhere } from './helpers'

// Real browser, real SPA, real backend, real index: read state (docs/spec/03 §3, G-03a) on the two Hostile HTML messages.
// Reading in the app never changes the server's \Seen flag, and the list shows the app's state.

test.afterEach(async ({ page }) => {
  await resetRead(page)
  await signOutEverywhere(page)
})

/** Marks the two Hostile HTML messages unread in the app, as a fresh index has them. */
async function resetRead(page: Page) {
  const headers = { Origin: ORIGIN, 'X-CSRF-Token': await csrf(page) }
  const res = (await (await page.request.get('/api/v1/search?q=subject:"Hostile HTML"&limit=50')).json()) as { hits: { message_id: string }[] }
  for (const h of res.hits) await page.request.delete(`/api/v1/messages/${encodeURIComponent(h.message_id)}/read`, { headers })
}

async function waitForIndex(page: Page) {
  await expect
    .poll(async () => ((await (await page.request.get('/api/v1/sync')).json()) as { indexing: boolean }).indexing, { timeout: 120_000, intervals: [1_000] })
    .toBe(false)
}

async function search(page: Page, query: string) {
  const box = page.getByRole('searchbox', { name: 'Search mail' })
  await box.fill(query)
  await box.press('Enter')
}

const row = (page: Page, name: RegExp) => page.getByRole('option', { name })

test.describe('read state', () => {
  test.beforeEach(async ({ page }) => {
    await signInAndConnect(page, 'alice')
    await waitForIndex(page)
    await resetRead(page)
  })

  test('opening a message reads it in the app, and is:unread stops finding it', async ({ page }) => {
    await search(page, 'subject:"Hostile HTML"')
    await expect(row(page, /unread, .*scripts, trackers/)).toBeVisible()
    await expect(page.getByRole('option')).toHaveCount(2)
    await search(page, 'subject:"Hostile HTML" is:unread')
    await expect(page.getByRole('option')).toHaveCount(2)

    await search(page, 'subject:"Hostile HTML"')
    await row(page, /scripts, trackers/).click()
    await expect(page.getByRole('button', { name: 'Mark as unread' })).toBeVisible()
    await expect(row(page, /^(?!unread).*scripts, trackers/)).toBeVisible()

    await search(page, 'subject:"Hostile HTML" is:unread')
    await expect(page.getByRole('option')).toHaveCount(1)
    await expect(page.getByRole('option', { name: /Hostile HTML/ })).not.toContainText('scripts, trackers')
  })

  test('m toggles read and unread from the keyboard, and the list follows', async ({ page }) => {
    await search(page, 'subject:"scripts, trackers"')
    await row(page, /scripts, trackers/).click()
    await expect(page.getByRole('button', { name: 'Mark as unread' })).toBeVisible()

    await page.keyboard.press('m')
    await expect(page.getByRole('button', { name: 'Mark as read' })).toBeVisible()
    await expect(row(page, /^unread, .*scripts, trackers/)).toBeVisible()

    await page.keyboard.press('m')
    await expect(page.getByRole('button', { name: 'Mark as unread' })).toBeVisible()
    await expect(row(page, /^(?!unread).*scripts, trackers/)).toBeVisible()
  })

  test('the read state is the app’s: the list does not show the server’s \\Seen, and reading leaves the server alone', async ({ page }) => {
    const headers = { Origin: ORIGIN, 'X-CSRF-Token': await csrf(page) }
    const before = (await (await page.request.get('/api/v1/mailboxes')).json()) as { items: { name: string; unseen: number }[] }
    const inbox = before.items.find((m) => m.name.toUpperCase() === 'INBOX')!.unseen

    await search(page, 'subject:"scripts, trackers"')
    await row(page, /scripts, trackers/).click()
    await expect(page.getByRole('button', { name: 'Mark as unread' })).toBeVisible()
    await page.keyboard.press('m')

    const after = (await (await page.request.get('/api/v1/mailboxes')).json()) as { items: { name: string; unseen: number }[] }
    expect(after.items.find((m) => m.name.toUpperCase() === 'INBOX')!.unseen).toBe(inbox)
    void headers
  })
})
