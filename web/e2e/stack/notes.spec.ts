import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { csrf, ORIGIN, signInAndConnect, signOutEverywhere } from './helpers'

// Real browser, real SPA, real backend, real index: notes and tag management (docs/spec/06 §1) on alice's seeded mailbox.

test.afterEach(async ({ page }) => {
  const token = await csrf(page)
  const headers = { Origin: ORIGIN, 'X-CSRF-Token': token }
  const tags = (await (await page.request.get('/api/v1/tags')).json()) as { tags: { id: number; name: string }[] }
  for (const t of tags.tags) if (t.name.startsWith('e2e')) await page.request.delete(`/api/v1/tags/${t.id}`, { headers })
  const noted = (await (await page.request.get('/api/v1/search?q=has:note&limit=100')).json()) as { hits: { message_id: string }[] }
  for (const h of noted.hits) await page.request.delete(`/api/v1/messages/${encodeURIComponent(h.message_id)}/note`, { headers })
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

test.describe('notes', () => {
  test.beforeEach(async ({ page }) => {
    await signInAndConnect(page, 'alice')
    await waitForIndex(page)
    await search(page, 'subject:"Hostile HTML"')
    await page.getByRole('option').first().click()
  })

  test('a note is written on a message, marked in the list, found with note: and has:note, and deleted', async ({ page }) => {
    const word = `zxq${Date.now()}`
    const region = page.getByRole('region', { name: 'Your note' })
    await region.getByRole('button', { name: 'Add a note…' }).click()
    await region.getByLabel(/^Your note/).fill(`remember to ask about ${word}`)
    await region.getByRole('button', { name: 'Save the note' }).click()
    await expect(region.getByText(`remember to ask about ${word}`)).toBeVisible()
    await expect(region.getByRole('status')).toContainText('Saved.')

    // The list marks the message, and the search language finds it.
    await expect(page.getByRole('img', { name: 'Has a note' }).first()).toBeVisible()
    await search(page, `note:${word}`)
    await expect(page.locator('.count')).toContainText('1 result')
    await search(page, 'has:note')
    await expect(page.locator('.count')).toContainText('1 result')

    // It is still there after the page is loaded again, and it can be taken away.
    await page.getByRole('option').first().click()
    await page.reload()
    await expect(page.locator('.count')).toContainText('1 result') // the results are back before a row is chosen
    await page.getByRole('option').first().click()
    const again = page.getByRole('region', { name: 'Your note' })
    await expect(again.getByText(`remember to ask about ${word}`)).toBeVisible()
    await again.getByRole('button', { name: 'Edit the note' }).click()
    await again.getByRole('button', { name: 'Delete the note' }).click()
    await expect(again.getByRole('button', { name: 'Add a note…' })).toBeVisible()
  })

  test('the note section has no serious accessibility problems', async ({ page }) => {
    const region = page.getByRole('region', { name: 'Your note' })
    await region.getByRole('button', { name: 'Add a note…' }).click()
    await expect(region.getByLabel(/^Your note/)).toBeVisible()
    const { violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag22aa']).analyze()
    expect(violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).slice(0, 2).join(' | ')}`)).toEqual([])
  })
})

test.describe('tag management', () => {
  test.beforeEach(async ({ page }) => {
    await signInAndConnect(page, 'alice')
    await waitForIndex(page)
    await search(page, 'subject:"Hostile HTML"')
  })

  async function makeTag(page: Page, name: string) {
    await page.getByRole('button', { name: 'Tag these…' }).click()
    const dialog = page.getByRole('dialog', { name: /^Tag / })
    await dialog.getByLabel('Name of the new tag').fill(name)
    await dialog.getByRole('button', { name: 'Make the tag and preview' }).click()
    await expect(dialog.getByRole('status')).toContainText('would change')
    await dialog.getByRole('button', { name: 'Add', exact: true }).click()
    await expect(page.getByRole('status').filter({ hasText: 'Tagged' })).toBeVisible()
  }

  test('a tag is renamed, given a colour, and deleted after a warning that says how many messages carry it', async ({ page }) => {
    const name = `e2e manage ${Date.now()}`
    await makeTag(page, name)
    const side = page.getByRole('navigation', { name: 'Tags' })
    await side.getByRole('button', { name: 'Manage', exact: true }).click()
    const dlg = page.getByRole('dialog', { name: 'Your tags' })
    await expect(dlg).toBeVisible()

    const renamed = `${name} renamed`
    const field = dlg.getByLabel(`Name of the tag “${name}”`)
    await field.fill(renamed)
    await field.press('Enter')
    await expect(dlg.getByLabel(`Name of the tag “${renamed}”`)).toHaveValue(renamed)
    await dlg.getByLabel(`Colour of “${renamed}”`).selectOption('hue-3')
    await expect(dlg.getByLabel(`Colour of “${renamed}”`)).toHaveValue('hue-3')

    await dlg.getByRole('button', { name: `Delete the tag “${renamed}”` }).click()
    await expect(dlg.getByRole('button', { name: /^Delete it from \d+ messages?$/ })).toBeVisible()
    await expect(dlg.getByRole('status')).toContainText('cannot be undone')
    await dlg.getByRole('button', { name: 'Keep' }).click()
    await expect(dlg.getByLabel(`Name of the tag “${renamed}”`)).toBeVisible()
    await dlg.getByRole('button', { name: `Delete the tag “${renamed}”` }).click()
    await dlg.getByRole('button', { name: /^Delete it from/ }).click()
    await expect(dlg.getByLabel(`Name of the tag “${renamed}”`)).toHaveCount(0)
    await dlg.getByRole('button', { name: 'Done' }).click()
  })

  test('the tag manager has no serious accessibility problems', async ({ page }) => {
    await makeTag(page, `e2e a11y ${Date.now()}`)
    await page.getByRole('navigation', { name: 'Tags' }).getByRole('button', { name: 'Manage', exact: true }).click()
    await expect(page.getByRole('dialog', { name: 'Your tags' })).toBeVisible()
    const { violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag22aa']).analyze()
    expect(violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).slice(0, 2).join(' | ')}`)).toEqual([])
  })
})
