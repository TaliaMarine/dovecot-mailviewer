import { expect, test, type Page } from '@playwright/test'
import { signInAndConnect, signOutEverywhere } from './helpers'

// Real browser, real SPA, real index: conversations (docs/spec/04 §3) in alice's seeded mailbox. The seed writes replies
// that name the messages before them, so a conversation with several messages exists.

test.afterEach(async ({ page }) => {
  await signOutEverywhere(page)
})

async function waitForIndex(page: Page) {
  await expect
    .poll(async () => ((await (await page.request.get('/api/v1/sync')).json()) as { indexing: boolean }).indexing, { timeout: 120_000, intervals: [1_000] })
    .toBe(false)
}

/** A conversation with at least two messages, found through the search itself. */
async function conversation(page: Page): Promise<{ thread: number; count: number }> {
  const res = (await (await page.request.get('/api/v1/search?q=in:any&limit=200')).json()) as { hits: { thread_id?: number }[] }
  const counts = new Map<number, number>()
  for (const h of res.hits) if (h.thread_id) counts.set(h.thread_id, (counts.get(h.thread_id) ?? 0) + 1)
  for (const [thread, count] of counts) {
    if (count < 2) continue
    const all = (await (await page.request.get(`/api/v1/search?q=${encodeURIComponent(`thread:${thread}`)}&limit=200`)).json()) as { hits: unknown[] }
    if (all.hits.length >= 2) return { thread, count: all.hits.length }
  }
  throw new Error('no conversation with two messages: is alice seeded (task seed)?')
}

test.describe('conversations', () => {
  test.beforeEach(async ({ page }) => {
    await signInAndConnect(page, 'alice')
    await waitForIndex(page)
  })

  test('a conversation is listed whole with thread:, and the reader opens it from one of its messages', async ({ page }) => {
    const { thread, count } = await conversation(page)

    await page.getByRole('searchbox', { name: 'Search mail' }).fill(`thread:${thread}`)
    await page.getByRole('searchbox', { name: 'Search mail' }).press('Enter')
    await expect(page.locator('.count')).toContainText(`${count} result`)

    // Open one message of the conversation, and ask the reader to show all of it.
    await page.getByRole('option').first().click()
    await page.getByRole('button', { name: 'Clear the search' }).click()
    await page.getByRole('searchbox', { name: 'Search mail' }).fill(`thread:${thread}`)
    await page.getByRole('searchbox', { name: 'Search mail' }).press('Enter')
    await page.getByRole('option').first().click()
    await page.getByRole('button', { name: 'Show the conversation' }).click()
    await expect(page.locator('.count')).toContainText(`${count} result`)
    await expect(page.getByRole('searchbox', { name: 'Search mail' })).toHaveValue(`thread:${thread}`)
  })

  test('results can be shown as one row for each conversation, with how many of its messages match', async ({ page }) => {
    const { thread, count } = await conversation(page)
    const box = page.getByRole('searchbox', { name: 'Search mail' })
    await box.fill('in:any')
    await box.press('Enter')
    await expect(page.locator('.count')).toContainText(/\d+ (results?|shown of)/)

    await page.getByRole('group', { name: 'Show results as' }).getByRole('button', { name: 'Conversations' }).click()
    await expect(page.locator('.count')).toContainText(/[\d,]+ conversations?, [\d,]+ messages?/)
    await expect(page).toHaveURL(/[?&]g=thread/)
    // A conversation of several messages is one row that says how many.
    await box.fill(`thread:${thread}`)
    await box.press('Enter')
    await expect(page.locator('.count')).toContainText(/1 conversation, \d+ messages?/)
    const row = page.getByRole('option').first()
    await expect(row.locator('.grp')).toHaveText(String(count))

    // Asking for the whole conversation lists its messages one by one again.
    await row.click()
    await page.getByRole('button', { name: 'Show the conversation' }).click()
    await expect(page.getByRole('group', { name: 'Show results as' }).getByRole('button', { name: 'Messages' })).toHaveAttribute('aria-pressed', 'true')
    await expect(page.locator('.count')).toContainText(`${count} result`)
  })

  test('the query thread: needs a number, and says so where it went wrong', async ({ page }) => {
    await page.getByRole('searchbox', { name: 'Search mail' }).fill('thread:mails')
    await page.getByRole('searchbox', { name: 'Search mail' }).press('Enter')
    await expect(page.getByRole('alert')).toContainText('write the id of a conversation')
  })
})
