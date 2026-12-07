import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { csrf, ORIGIN, signInAndConnect, signOutEverywhere } from './helpers'

// Real browser, real SPA, real backend, real index: ignoring mail (docs/spec/06 §8) against alice's seeded mailbox. The
// Hostile HTML messages are the ones these tests hide and show again.

test.afterEach(async ({ page }) => {
  await resetIgnore(page)
  await signOutEverywhere(page)
})

/**
 * Puts the ignore state back the way the seed leaves it: every rule removed, every manual ignore taken away. (An
 * exception made on an earlier run stays, since nothing can take it away; these tests make none that outlives them.)
 */
async function resetIgnore(page: Page) {
  const token = await csrf(page)
  const headers = { Origin: ORIGIN, 'X-CSRF-Token': token }
  const rules = (await (await page.request.get('/api/v1/ignore/rules')).json()) as { rules: { id: number }[] }
  for (const r of rules.rules) await page.request.delete(`/api/v1/ignore/rules/${r.id}`, { headers })
  const hidden = (await (await page.request.get('/api/v1/search?q=in:ignored&limit=200')).json()) as { hits: { message_id: string }[] }
  for (const h of hidden.hits) await page.request.delete(`/api/v1/ignore/messages/${encodeURIComponent(h.message_id)}`, { headers })
}

async function waitForIndex(page: Page) {
  await expect
    .poll(
      async () => ((await (await page.request.get('/api/v1/sync')).json()) as { indexing: boolean }).indexing,
      { timeout: 120_000, intervals: [1_000] },
    )
    .toBe(false)
}

async function search(page: Page, query: string) {
  const box = page.getByRole('searchbox', { name: 'Search mail' })
  await box.fill(query)
  await box.press('Enter')
}

test.describe('ignoring mail', () => {
  test.beforeEach(async ({ page }) => {
    await signInAndConnect(page, 'alice')
    await waitForIndex(page)
    await resetIgnore(page)
  })

  test('a message is ignored from the reader: it leaves search, and the Ignored view shows it with its reason', async ({ page }) => {
    // Two seeded messages share "Hostile HTML"; this test hides only the one with "scripts, trackers" in its subject.
    const one = 'subject:"scripts, trackers"'
    await search(page, one)
    await page.getByRole('option', { name: /scripts, trackers/ }).first().click()
    await page.getByRole('button', { name: 'Ignore this message' }).click()
    await expect(page.getByRole('region', { name: 'Reader' })).toContainText('Hidden from search, counts and the folders')

    await search(page, one)
    await expect(page.getByText('No message matches this search.')).toBeVisible()

    await search(page, `in:ignored ${one}`)
    await expect(page.getByRole('alert')).toHaveCount(0)
    await expect(page.locator('.count')).toContainText(/1 result/)
    await expect(page.getByRole('option', { name: /scripts, trackers/ }).first()).toBeVisible()
    await expect(page.getByText(/Hidden mail: 1/)).toBeVisible()
    await page.getByRole('option', { name: /scripts, trackers/ }).first().click()
    await expect(page.getByRole('region', { name: 'Reader' })).toContainText('Hidden from search, counts and the folders, by hand')
  })

  test('a hidden message is shown again from the Ignored view', async ({ page }) => {
    await search(page, 'subject:"Hostile HTML"')
    await page.getByRole('option', { name: /Hostile HTML/ }).first().click()
    await page.getByRole('button', { name: 'Ignore this message' }).click()
    await expect(page.getByRole('button', { name: 'Show it again' })).toBeVisible()

    await search(page, 'in:ignored subject:"Hostile HTML"')
    await page.getByRole('option', { name: /Hostile HTML/ }).first().click()
    await page.getByRole('button', { name: 'Show it again' }).click()
    await expect(page.getByRole('button', { name: 'Ignore this message' })).toBeVisible()

    await search(page, 'subject:"Hostile HTML"')
    await expect(page.getByRole('option', { name: /Hostile HTML/ }).first()).toBeVisible()
  })

  test('a hidden message leaves its folder too, and the folder count counts only what is shown', async ({ page }) => {
    const count = async () => Number((await page.locator('.count').innerText()).replace(/[^\d]/g, ''))
    await expect(page.locator('.count')).toContainText(/\d[\d,]* messages/)
    const before = await count()

    await search(page, 'subject:"scripts, trackers"')
    await page.getByRole('option', { name: /scripts, trackers/ }).first().click()
    await page.getByRole('button', { name: 'Ignore this message' }).click()
    await expect(page.getByRole('button', { name: 'Show it again' })).toBeVisible()

    await page.getByRole('button', { name: 'Back to folders' }).click()
    await expect(page.getByRole('navigation', { name: 'Folders' })).toBeVisible()
    await expect.poll(count).toBe(before - 1)
  })

  test('a rule is previewed, made, then deleted, and the Ignored view says what changed', async ({ page }) => {
    await search(page, 'subject:"Hostile HTML"')
    await page.getByRole('button', { name: 'Ignore these from now on…' }).click()

    const dialog = page.getByRole('dialog', { name: 'Ignore these from now on?' })
    await expect(dialog).toBeVisible()
    await expect(dialog).toContainText(/2 messages would be hidden/)
    await expect(dialog).toContainText('Hostile HTML')
    // Nothing is hidden yet: the preview changes nothing.
    await page.request.get('/api/v1/search?q=subject:"Hostile HTML"&limit=50').then(async (r) => expect(((await r.json()) as { hits: unknown[] }).hits.length).toBe(2))

    await dialog.getByRole('button', { name: 'Ignore 2 from now on' }).click()
    await expect(dialog).toBeHidden()
    await expect(page.getByRole('status').filter({ hasText: 'Rule made' })).toBeVisible()
    await search(page, 'subject:"Hostile HTML"')
    await expect(page.getByText('No message matches this search.')).toBeVisible()

    const rail = page.getByRole('navigation', { name: 'Search filters' })
    await expect(rail.getByRole('heading', { name: 'Ignore rules' })).toBeVisible()
    await rail.getByRole('button', { name: 'Delete the rule subject:"Hostile HTML"' }).click()
    await expect(page.getByRole('status').filter({ hasText: 'Rule deleted. Hidden mail went from 2 to 0.' })).toBeVisible()
    await expect(page.getByRole('option', { name: /Hostile HTML/ }).first()).toBeVisible()
  })

  test('the Ignored view and the rule dialog have no serious accessibility problems', async ({ page }) => {
    await search(page, 'subject:"Hostile HTML"')
    await page.getByRole('button', { name: 'Ignore these from now on…' }).click()
    await expect(page.getByRole('dialog')).toBeVisible()
    const dialogScan = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag22aa']).analyze()
    expect(dialogScan.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => v.id)).toEqual([])
    await page.keyboard.press('Escape')

    await search(page, 'in:ignored')
    const viewScan = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag22aa']).analyze()
    expect(viewScan.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => v.id)).toEqual([])
  })
})
