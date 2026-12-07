import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { csrf, ORIGIN, signInAndConnect, signOutEverywhere } from './helpers'

// Real browser, real SPA, real backend, real index: lenses (docs/spec/05 §6) against alice's seeded mailbox. The two
// Hostile HTML messages are what these lenses match.

test.afterEach(async ({ page }) => {
  await reset(page)
  await signOutEverywhere(page)
})

/** Takes away every lens, rule and manual ignore these tests may have made. */
async function reset(page: Page) {
  const headers = { Origin: ORIGIN, 'X-CSRF-Token': await csrf(page) }
  const lenses = (await (await page.request.get('/api/v1/lenses')).json()) as { lenses: { id: number }[] }
  for (const l of lenses.lenses) await page.request.delete(`/api/v1/lenses/${l.id}`, { headers })
  const rules = (await (await page.request.get('/api/v1/ignore/rules')).json()) as { rules: { id: number }[] }
  for (const r of rules.rules) await page.request.delete(`/api/v1/ignore/rules/${r.id}`, { headers })
  const hidden = (await (await page.request.get('/api/v1/search?q=in:ignored&limit=200')).json()) as { hits: { message_id: string }[] }
  for (const h of hidden.hits) await page.request.delete(`/api/v1/ignore/messages/${encodeURIComponent(h.message_id)}`, { headers })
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

const lenses = (page: Page) => page.getByRole('navigation', { name: 'Lenses' })
const saved = (page: Page) => lenses(page).getByRole('list', { name: 'Saved lenses' })

async function saveLens(page: Page, name: string) {
  await page.getByRole('button', { name: 'Save as a lens' }).click()
  const dialog = page.getByRole('dialog', { name: 'Save as a lens' })
  await dialog.getByLabel('Name').fill(name)
  await dialog.getByRole('button', { name: 'Save lens' }).click()
  return dialog
}

test.describe('lenses', () => {
  test.beforeEach(async ({ page }) => {
    await signInAndConnect(page, 'alice')
    await waitForIndex(page)
    await reset(page)
  })

  test('a search is saved as a lens, which shows how many it holds and opens its query again', async ({ page }) => {
    await search(page, 'subject:"Hostile HTML"')
    const dialog = await saveLens(page, 'Hostile mail')
    await expect(dialog).toBeHidden()

    const row = lenses(page).getByRole('button', { name: /^Hostile mail/ })
    await expect(row).toBeVisible()
    await expect(row).toContainText('2')
    await expect(row).toContainText('arrived in the last 12 weeks')

    // Elsewhere, then back: opening the lens puts its query in the box and runs it.
    await page.getByRole('button', { name: 'Clear the search' }).click()
    await expect(page.getByRole('searchbox', { name: 'Search mail' })).toHaveValue('')
    await row.click()
    await expect(page.getByRole('searchbox', { name: 'Search mail' })).toHaveValue('subject:"Hostile HTML"')
    await expect(page.getByRole('option', { name: /Hostile HTML/ }).first()).toBeVisible()
    await expect(row).toHaveAttribute('aria-current', 'true')
  })

  test('a message that is ignored leaves the lens count', async ({ page }) => {
    await search(page, 'subject:"Hostile HTML"')
    await saveLens(page, 'Hostile mail')
    const row = lenses(page).getByRole('button', { name: /^Hostile mail/ })
    await expect(row).toContainText('2')

    await page.getByRole('option', { name: /scripts, trackers/ }).first().click()
    await page.getByRole('button', { name: 'Ignore this message' }).click()
    await expect(page.getByRole('button', { name: 'Show it again' })).toBeVisible()
    await expect(lenses(page).getByRole('button', { name: /^Hostile mail/ })).not.toContainText(/\b2\b/)
    await expect(lenses(page).getByRole('button', { name: /^Hostile mail/ })).toContainText('1')
  })

  test('a name that is taken is refused with its reason, and nothing is saved twice', async ({ page }) => {
    await search(page, 'subject:"Hostile HTML"')
    await saveLens(page, 'Hostile mail')
    await expect(lenses(page).getByRole('button', { name: /^Hostile mail/ })).toBeVisible()

    await search(page, 'subject:"scripts, trackers"')
    const dialog = await saveLens(page, 'hostile MAIL')
    await expect(dialog.getByRole('alert')).toContainText('exists already')
    await dialog.getByRole('button', { name: 'Cancel' }).click()
    await expect(lenses(page).getByRole('button', { name: /^Hostile mail/ })).toHaveCount(1)
  })

  test('a template is added, and a lens is deleted', async ({ page }) => {
    await lenses(page).getByText('Start from a template').click()
    await lenses(page).getByRole('button', { name: 'Flagged' }).click()
    const row = saved(page).getByRole('button', { name: /^Flagged/ })
    await expect(row).toBeVisible()

    await lenses(page).getByRole('button', { name: 'Delete the lens Flagged' }).click()
    await expect(row).toHaveCount(0)
  })

  test('the lenses and their dialog have no serious accessibility problems', async ({ page }) => {
    await search(page, 'subject:"Hostile HTML"')
    await saveLens(page, 'Hostile mail')
    await expect(lenses(page).getByRole('button', { name: /^Hostile mail/ })).toBeVisible()
    const listScan = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag22aa']).analyze()
    expect(listScan.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).slice(0, 2).join(' | ')}`)).toEqual([])

    await page.getByRole('button', { name: 'Save as a lens' }).click()
    await expect(page.getByRole('dialog')).toBeVisible()
    const dialogScan = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag22aa']).analyze()
    expect(dialogScan.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => v.id)).toEqual([])
  })
})
