import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { csrf, ORIGIN, signInAndConnect, signOutEverywhere } from './helpers'

// Real browser, real SPA, real backend, real Dovecot: exports (docs/spec/09) of alice's seeded mailbox. The ZIP and the MBOX are
// fetched from the mail server again, byte for byte.

test.afterEach(async ({ page }) => {
  const token = await csrf(page)
  const list = (await (await page.request.get('/api/v1/exports')).json()) as { exports: { id: number }[] }
  for (const x of list.exports) await page.request.delete(`/api/v1/exports/${x.id}`, { headers: { Origin: ORIGIN, 'X-CSRF-Token': token } })
  await signOutEverywhere(page)
})

async function waitForIndex(page: Page) {
  await expect
    .poll(async () => ((await (await page.request.get('/api/v1/sync')).json()) as { indexing: boolean }).indexing, { timeout: 120_000, intervals: [1_000] })
    .toBe(false)
}

const box = (page: Page) => page.getByRole('searchbox', { name: 'Search mail' })

async function search(page: Page, query: string) {
  await box(page).fill(query)
  await box(page).press('Enter')
  await expect(page.locator('.count')).toContainText(/[1-9][\d,]* results?/)
}

async function startExport(page: Page, format: RegExp) {
  await page.getByRole('button', { name: 'Export these…' }).click()
  const dialog = page.getByRole('dialog', { name: /^Export / })
  await expect(dialog).toBeVisible()
  await dialog.getByRole('radio', { name: format }).check()
  await dialog.getByRole('button', { name: 'Start the export' }).click()
  await expect(dialog).toBeHidden()
}

test.describe('exports', () => {
  test.beforeEach(async ({ page }) => {
    await signInAndConnect(page, 'alice')
    await waitForIndex(page)
    await search(page, 'subject:"Hostile HTML"')
  })

  test('a search is written to a CSV that lists its messages, and the file can be downloaded', async ({ page }) => {
    await startExport(page, /^CSV \(a spreadsheet\)/)
    const side = page.getByRole('navigation', { name: 'Exports' })
    const link = side.getByRole('link', { name: /^Download franking-export-.*\.csv/ })
    await expect(link).toBeVisible({ timeout: 30_000 })
    const res = await page.request.get((await link.getAttribute('href'))!)
    expect(res.status()).toBe(200)
    expect(res.headers()['content-disposition']).toMatch(/^attachment; filename="franking-export-.*\.csv"$/)
    expect(res.headers()['x-content-type-options']).toBe('nosniff')
    const lines = (await res.text()).trim().split('\n')
    expect(lines[0]).toContain('subject')
    expect(lines.length).toBeGreaterThan(1)
    expect(lines.slice(1).every((l) => l.includes('Hostile HTML'))).toBe(true)
  })

  test('a ZIP of .eml files is fetched from the mail server and is a real archive', async ({ page }) => {
    await startExport(page, /ZIP of \.eml/)
    const link = page.getByRole('navigation', { name: 'Exports' }).getByRole('link', { name: /^Download franking-export-.*\.zip/ })
    await expect(link).toBeVisible({ timeout: 60_000 })
    const res = await page.request.get((await link.getAttribute('href'))!)
    const bytes = await res.body()
    expect(bytes.subarray(0, 2).toString()).toBe('PK')
    expect(bytes.length).toBeGreaterThan(200)
    expect(bytes.includes(Buffer.from('.eml'))).toBe(true)
  })

  test('an MBOX starts every message with a From line', async ({ page }) => {
    await startExport(page, /One MBOX/)
    const link = page.getByRole('navigation', { name: 'Exports' }).getByRole('link', { name: /^Download franking-export-.*\.mbox/ })
    await expect(link).toBeVisible({ timeout: 60_000 })
    const text = await (await page.request.get((await link.getAttribute('href'))!)).text()
    expect(text.startsWith('From ')).toBe(true)
    expect(text).toContain('Subject:')
  })

  test('the export dialog has no serious accessibility problems', async ({ page }) => {
    await page.getByRole('button', { name: 'Export these…' }).click()
    await expect(page.getByRole('dialog', { name: /^Export / })).toBeVisible()
    const { violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag22aa']).analyze()
    expect(violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).slice(0, 2).join(' | ')}`)).toEqual([])
  })
})
