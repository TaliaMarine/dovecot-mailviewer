import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { csrf, ORIGIN, signInAndConnect, signOutEverywhere } from './helpers'

// Real browser, real SPA, real backend, real index: tags and bulk actions (docs/spec/06 §1, 12 §7) on alice's seeded mailbox.

test.afterEach(async ({ page }) => {
  await removeTestTags(page)
  await signOutEverywhere(page)
})

/** Deletes the tags these tests made, which takes them off every message. */
async function removeTestTags(page: Page) {
  const token = await csrf(page)
  const headers = { Origin: ORIGIN, 'X-CSRF-Token': token }
  const list = (await (await page.request.get('/api/v1/tags')).json()) as { tags: { id: number; name: string }[] }
  for (const t of list.tags) if (t.name.startsWith('e2e ')) await page.request.delete(`/api/v1/tags/${t.id}`, { headers })
}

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

test.describe('tags', () => {
  test.beforeEach(async ({ page }) => {
    await signInAndConnect(page, 'alice')
    await waitForIndex(page)
  })

  test('the results of a search are tagged after a preview, and found by the tag', async ({ page }) => {
    const name = `e2e ${Date.now()}`
    await search(page, 'subject:"Hostile HTML"')
    const count = Number((await page.locator('.count').innerText()).match(/([\d,]+) result/)![1]!.replace(/,/g, ''))

    await page.getByRole('button', { name: 'Tag these…' }).click()
    const dialog = page.getByRole('dialog', { name: /^Tag / })
    await expect(dialog).toBeVisible()
    // There is no tag yet, so the dialog asks for a name, makes the tag and shows what applying it would do.
    await dialog.getByLabel('Name of the new tag').fill(name)
    await dialog.getByRole('button', { name: 'Make the tag and preview' }).click()
    await expect(dialog.getByRole('status')).toContainText(`${count} of ${count} messages would change`)
    await expect(dialog.getByRole('status')).toContainText('INBOX')

    // Nothing has been tagged yet: the tag exists and carries no message.
    const before = (await (await page.request.get('/api/v1/tags')).json()) as { tags: { name: string; count: number }[] }
    expect(before.tags.find((t) => t.name === name)?.count).toBe(0)

    await dialog.getByRole('button', { name: 'Add', exact: true }).click()
    await expect(page.getByRole('status').filter({ hasText: `Tagged ${count}` })).toBeVisible()
    // The sidebar lists the tag with its count, and the rows show it.
    const side = page.getByRole('navigation', { name: 'Tags' })
    await expect(side.getByRole('button', { name })).toContainText(String(count))
    await expect(page.locator('.tag', { hasText: name }).first()).toBeVisible()

    // Choosing the tag searches for it.
    await side.getByRole('button', { name }).click()
    await expect(box(page)).toHaveValue(`tag:"${name}"`)
    await expect(page.locator('.count')).toContainText(`${count} result`)
  })

  test('the Undo of the notice takes the tag off the messages it was just put on', async ({ page }) => {
    const name = `e2e undo ${Date.now()}`
    await search(page, 'subject:"Hostile HTML"')
    await page.getByRole('button', { name: 'Tag these…' }).click()
    const dialog = page.getByRole('dialog', { name: /^Tag / })
    await dialog.getByLabel('Name of the new tag').fill(name)
    await dialog.getByRole('button', { name: 'Make the tag and preview' }).click()
    await expect(dialog.getByRole('status')).toContainText('would change')
    await dialog.getByRole('button', { name: 'Add', exact: true }).click()
    const note = page.getByRole('status').filter({ hasText: 'Tagged' })
    await expect(note).toBeVisible()
    await note.getByRole('button', { name: 'Undo' }).click()
    await expect(page.getByRole('status').filter({ hasText: 'Undone.' })).toBeVisible()
    const tags = (await (await page.request.get('/api/v1/tags')).json()) as { tags: { name: string; count: number }[] }
    expect(tags.tags.find((t) => t.name === name)?.count).toBe(0)
  })

  test('a message is tagged from the reader with l', async ({ page }) => {
    const name = `e2e one ${Date.now()}`
    await search(page, 'subject:"Hostile HTML"')
    await page.getByRole('option').first().click()
    await page.keyboard.press('l')
    const dialog = page.getByRole('dialog', { name: 'Tag this message' })
    await expect(dialog).toBeVisible()
    await dialog.getByLabel('Name of the new tag').fill(name)
    await dialog.getByRole('button', { name: 'Make the tag and preview' }).click()
    await expect(dialog.getByRole('status')).toContainText('1 of 1 messages would change')
    await dialog.getByRole('button', { name: 'Add', exact: true }).click()
    await expect(page.getByRole('status').filter({ hasText: 'Tagged 1 message' })).toBeVisible()
    await expect(page.getByRole('navigation', { name: 'Tags' }).getByRole('button', { name })).toContainText('1')
  })

  test('the tag dialog has no serious accessibility problems', async ({ page }) => {
    await search(page, 'subject:"Hostile HTML"')
    await page.getByRole('button', { name: 'Tag these…' }).click()
    await expect(page.getByRole('dialog', { name: /^Tag / })).toBeVisible()
    const { violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag22aa']).analyze()
    expect(violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).slice(0, 2).join(' | ')}`)).toEqual([])
  })
})
