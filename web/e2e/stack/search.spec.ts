import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { atPath, signInAndConnect, signOutEverywhere } from './helpers'

// Real browser, real SPA, real backend, real index: the search screen against alice's seeded mailbox (task seed). These
// tests need the index built, so they wait for the sync to finish before they search.

test.afterEach(async ({ page }) => {
  await signOutEverywhere(page)
})

/** Waits until the sync reports that no folder is still being indexed (the server's own word, GET /api/v1/sync). */
async function waitForIndex(page: Page) {
  await expect
    .poll(
      async () => {
        const res = await page.request.get('/api/v1/sync')
        return ((await res.json()) as { indexing: boolean }).indexing
      },
      { timeout: 120_000, intervals: [1_000] },
    )
    .toBe(false)
}

async function search(page: Page, query: string) {
  const box = page.getByRole('searchbox', { name: 'Search mail' })
  await box.fill(query)
  await box.press('Enter')
}

const timeline = (page: Page) => page.getByRole('region', { name: 'Messages by month' })

test.describe('searching the index', () => {
  test.beforeEach(async ({ page }) => {
    await signInAndConnect(page, 'alice')
    await waitForIndex(page)
  })

  test('a search shows its results, the folders and the timeline', async ({ page }) => {
    await search(page, 'subject:"Hostile HTML"')
    await expect(page.getByRole('heading', { name: 'Search results' })).toBeVisible()
    await expect(page.locator('.count')).toContainText(/[1-9]\d* results?/)
    await expect(page.getByRole('option', { name: /Hostile HTML/ }).first()).toBeVisible()

    const rail = page.getByRole('navigation', { name: 'Search filters' })
    await expect(rail.getByRole('button', { name: /INBOX/ })).toBeVisible()
    await expect(timeline(page).getByRole('heading', { name: 'Messages by month' })).toBeVisible()
    expect(new URL(page.url()).searchParams.get('q')).toBe('subject:"Hostile HTML"')
  })

  test('the query is kept in the address, so a reload shows the same results', async ({ page }) => {
    await search(page, 'subject:"Hostile HTML"')
    await expect(page.getByRole('option', { name: /Hostile HTML/ }).first()).toBeVisible()
    await expect(page).toHaveURL(/[?&]q=/)
    await page.reload()
    await expect(page.getByRole('heading', { name: 'Search results' })).toBeVisible()
    await expect(page.getByRole('option', { name: /Hostile HTML/ }).first()).toBeVisible()
  })

  test('choosing a folder adds it to the query, and the folder facet keeps its own count', async ({ page }) => {
    await search(page, 'subject:"Hostile HTML"')
    const rail = page.getByRole('navigation', { name: 'Search filters' })
    const inbox = rail.getByRole('button', { name: /INBOX/ })
    await inbox.click()
    await expect(inbox).toHaveAttribute('aria-pressed', 'true')
    await expect.poll(() => new URL(page.url()).searchParams.get('q')).toBe('subject:"Hostile HTML" in:INBOX')
    await inbox.click()
    await expect.poll(() => new URL(page.url()).searchParams.get('q')).toBe('subject:"Hostile HTML"')
  })

  test('a timeline month chooses its date, and choosing it again takes the date back out', async ({ page }) => {
    await search(page, 'subject:"Hostile HTML"')
    const month = timeline(page).locator('button.bar:not(:disabled)').first()
    await month.click()
    await expect.poll(() => new URL(page.url()).searchParams.get('q')).toMatch(/date:\d{4}-\d{2}$/)
    await expect(month).toHaveAttribute('aria-pressed', 'true')
    await month.click()
    await expect.poll(() => new URL(page.url()).searchParams.get('q')).toBe('subject:"Hostile HTML"')
  })

  test('dragging across the timeline opens the month the drag ends on', async ({ page }) => {
    await search(page, 'in:any')
    const bars = timeline(page).locator('button.bar:not(:disabled)')
    await expect(bars.first()).toBeVisible()
    const target = await bars.last().getAttribute('data-month')
    const from = (await bars.first().boundingBox())!
    const to = (await bars.last().boundingBox())!
    await page.mouse.move(from.x + from.width / 2, from.y + from.height / 2)
    await page.mouse.down()
    await page.mouse.move(to.x + to.width / 2, to.y + to.height / 2, { steps: 10 })
    await page.mouse.up()
    await expect.poll(() => new URL(page.url()).searchParams.get('q')).toBe(`in:any date:${target}`)
  })

  test('the text of a PDF attachment finds its message, and has:pdf lists the messages that carry one', async ({ page }) => {
    // The seed attaches a PDF that says "Jaarrapport 2025" to one message of the inbox. The text pass reads it once the
    // index has caught up, which the wait for the index covers.
    await search(page, 'Jaarrapport')
    await expect(page.getByRole('option', { name: /Rapport met bijlage/ }).first()).toBeVisible()
    // The list marks where the word is: here it is only in the attachment's text.
    await expect(page.locator('mark.hit', { hasText: /jaarrapport/i }).first()).toBeVisible()
    await search(page, 'has:pdf')
    await expect(page.locator('.count')).toContainText(/[1-9]\d* results?/)
  })

  test('the clauses of the query are chips that can be removed, left out and edited', async ({ page }) => {
    await search(page, 'subject:"Hostile HTML" in:INBOX')
    const chips = page.getByRole('list', { name: 'Search terms' })
    await expect(chips.getByRole('listitem')).toHaveCount(2)

    // Leaving a clause out writes a minus in front of it; the box shows the query that ran.
    await chips.getByRole('button', { name: 'Leave out in:INBOX' }).click()
    await expect(page.getByRole('searchbox', { name: 'Search mail' })).toHaveValue('subject:"Hostile HTML" -in:INBOX')
    await expect(chips.getByRole('button', { name: 'Include -in:INBOX again' })).toBeVisible()

    // Removing one takes it out of the query and runs it again.
    await chips.getByRole('button', { name: 'Remove -in:INBOX' }).click()
    await expect(page.getByRole('searchbox', { name: 'Search mail' })).toHaveValue('subject:"Hostile HTML"')
    await expect(chips.getByRole('listitem')).toHaveCount(1)

    // Editing selects the clause in the box.
    await chips.getByRole('button', { name: /^Edit subject/ }).click()
    const selected = await page.getByRole('searchbox', { name: 'Search mail' }).evaluate((el: HTMLInputElement) => el.value.slice(el.selectionStart ?? 0, el.selectionEnd ?? 0))
    expect(selected).toBe('subject:"Hostile HTML"')
  })

  test('a query the server cannot answer says why, where it went wrong', async ({ page }) => {
    await search(page, 'budget tag:work')
    const alert = page.getByRole('alert')
    await expect(alert).toContainText('not available yet')
    await expect(alert).toContainText('character 8')
    await expect(page.getByRole('searchbox', { name: 'Search mail' })).toHaveAttribute('aria-invalid', 'true')
  })

  test('the search box is reached with a slash, and an empty search goes back to the folders', async ({ page }) => {
    await page.locator('body').click()
    await page.keyboard.press('/')
    await expect(page.getByRole('searchbox', { name: 'Search mail' })).toBeFocused()
    await search(page, 'subject:"Hostile HTML"')
    await expect(page.getByRole('heading', { name: 'Search results' })).toBeVisible()
    await page.getByRole('button', { name: 'Clear the search' }).click()
    await expect(page.getByRole('navigation', { name: 'Folders' })).toBeVisible()
    await expect(page).toHaveURL(atPath('/m'))
  })

  test('opening a result shows the message in the reader', async ({ page }) => {
    await search(page, 'subject:"Hostile HTML"')
    await page.getByRole('option', { name: /Hostile HTML/ }).first().click()
    await expect(page.getByRole('region', { name: 'Reader' })).toContainText('Hostile HTML')
  })

  test('the search screen has no serious accessibility problems', async ({ page }) => {
    await search(page, 'subject:"Hostile HTML"')
    await expect(page.getByRole('option').first()).toBeVisible()
    const { violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag22aa']).analyze()
    expect(violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).slice(0, 2).join(' | ')}`)).toEqual([])
  })
})
