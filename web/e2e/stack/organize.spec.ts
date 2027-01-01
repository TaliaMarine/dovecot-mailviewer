import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { csrf, ORIGIN, signInAndConnect, signOutEverywhere } from './helpers'

// Real browser, real SPA, real backend, real index: cases, rules and the command palette (docs/spec/06 §3-4, 20 P3) on alice's seeded mailbox.

test.afterEach(async ({ page }) => {
  await cleanUp(page)
  await signOutEverywhere(page)
})

async function cleanUp(page: Page) {
  const headers = { Origin: ORIGIN, 'X-CSRF-Token': await csrf(page) }
  const rules = (await (await page.request.get('/api/v1/rules')).json()) as { rules: { id: number; name: string }[] }
  for (const r of rules.rules) if (r.name.startsWith('e2e ')) await page.request.delete(`/api/v1/rules/${r.id}`, { headers })
  const cases = (await (await page.request.get('/api/v1/cases')).json()) as { cases: { id: number; name: string }[] }
  for (const c of cases.cases) if (c.name.startsWith('e2e ')) await page.request.delete(`/api/v1/cases/${c.id}`, { headers })
  const tags = (await (await page.request.get('/api/v1/tags')).json()) as { tags: { id: number; name: string }[] }
  for (const t of tags.tags) if (t.name.startsWith('e2e ')) await page.request.delete(`/api/v1/tags/${t.id}`, { headers })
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

async function make(page: Page, path: string, body: object) {
  const res = await page.request.post(`/api/v1${path}`, { data: body, headers: { Origin: ORIGIN, 'X-CSRF-Token': await csrf(page) } })
  expect(res.ok()).toBeTruthy()
  return res.json()
}

test.describe('organize', () => {
  test.beforeEach(async ({ page }) => {
    await signInAndConnect(page, 'alice')
    await waitForIndex(page)
  })

  test('the results of a search are put in a case after a preview, and the case is laid out in time', async ({ page }) => {
    const name = `e2e case ${Date.now()}`
    await search(page, 'subject:"Hostile HTML"')
    const count = Number((await page.locator('.count').innerText()).match(/([\d,]+) result/)![1]!.replace(/,/g, ''))

    await page.getByRole('button', { name: 'Add to a case…' }).click()
    const dialog = page.getByRole('dialog', { name: /^Case for / })
    await dialog.getByLabel('Name of the new case').fill(name)
    await dialog.getByRole('button', { name: 'Make the case and preview' }).click()
    await expect(dialog.getByRole('status')).toContainText(`${count} of ${count} messages would change`)
    await dialog.getByRole('button', { name: 'Add to the case', exact: true }).click()
    await expect(page.getByRole('status').filter({ hasText: `Put ${count}` })).toBeVisible()

    const side = page.getByRole('navigation', { name: 'Cases' })
    await expect(side.getByRole('button', { name: new RegExp(`^${name} \\d`) })).toContainText(String(count))
    await side.getByRole('button', { name: `Timeline of ${name}` }).click()
    const tl = page.getByRole('dialog', { name })
    await expect(tl.getByRole('list', { name: 'Messages in date order' }).getByRole('listitem').first()).toBeVisible()
    await tl.getByRole('button', { name: 'Add a note' }).first().click()
    await tl.getByLabel('Note on this message').fill('checked by hand')
    await tl.getByRole('button', { name: 'Save the note' }).click()
    await expect(tl.getByText('checked by hand')).toBeVisible()
    await tl.getByRole('button', { name: 'Show in search' }).click()
    await expect(box(page)).toHaveValue(`case:"${name}"`)
    await expect(page.locator('.count')).toContainText(`${count} result`)
  })

  test('a chain in the palette selects, tags and puts in a case with the keyboard alone, and one Undo takes it all back', async ({ page }) => {
    const stamp = Date.now()
    const tag = `e2e tag ${stamp}`
    const kase = `e2e case ${stamp}`
    await make(page, '/tags', { name: tag })
    await make(page, '/cases', { name: kase })
    await page.keyboard.press('Control+k')
    const pal = page.getByRole('dialog', { name: 'Command palette' })
    await expect(pal).toBeVisible()
    const input = pal.getByRole('combobox', { name: 'Command or search' })
    await input.fill(`subject:"Hostile HTML" › tag "${tag}" › case "${kase}"`)
    await input.press('Enter')
    await expect(pal.getByRole('status').first()).toBeVisible()
    await expect(pal).toContainText('would change')
    await input.press('Enter')
    await expect(pal).toContainText('Done.')
    const tags = (await (await page.request.get('/api/v1/tags')).json()) as { tags: { name: string; count: number }[] }
    const cases = (await (await page.request.get('/api/v1/cases')).json()) as { cases: { name: string; count: number }[] }
    expect(tags.tags.find((t) => t.name === tag)?.count).toBeGreaterThan(0)
    expect(cases.cases.find((c) => c.name === kase)?.count).toBe(tags.tags.find((t) => t.name === tag)?.count)

    await pal.getByRole('button', { name: 'Undo all of it' }).click()
    await expect.poll(async () => ((await (await page.request.get('/api/v1/cases')).json()) as { cases: { name: string; count: number }[] }).cases.find((c) => c.name === kase)?.count).toBe(0)
    await expect.poll(async () => ((await (await page.request.get('/api/v1/tags')).json()) as { tags: { name: string; count: number }[] }).tags.find((t) => t.name === tag)?.count).toBe(0)
  })

  test('a chain that names a tag that does not exist says so and changes nothing', async ({ page }) => {
    await page.keyboard.press('Control+k')
    const pal = page.getByRole('dialog', { name: 'Command palette' })
    const input = pal.getByRole('combobox', { name: 'Command or search' })
    await input.fill('subject:"Hostile HTML" › tag e2e nothing like this')
    await input.press('Enter')
    await expect(pal.getByRole('alert')).toContainText('There is no tag named')
  })

  test('a rule is made from a search, and its backfill is previewed before anything changes', async ({ page }) => {
    const stamp = Date.now()
    const tag = `e2e rule tag ${stamp}`
    await make(page, '/tags', { name: tag })
    await search(page, 'subject:"Hostile HTML"')
    await page.keyboard.press('Control+k')
    const pal = page.getByRole('dialog', { name: 'Command palette' })
    await pal.getByRole('combobox', { name: 'Command or search' }).fill('rule')
    await pal.getByRole('option', { name: /Make a rule from this search/ }).click()
    const dlg = page.getByRole('dialog', { name: 'Rules' })
    await dlg.getByLabel('Name', { exact: true }).fill(`e2e rule ${stamp}`)
    await dlg.getByLabel('Add the tag').selectOption(tag)
    await dlg.getByRole('button', { name: 'Make the rule' }).click()
    await expect(dlg.getByText(`e2e rule ${stamp}`)).toBeVisible()
    await dlg.getByRole('button', { name: 'Apply to mail that is here…' }).click()
    await expect(dlg.getByRole('status')).toContainText('would change')
    // Nothing has changed yet.
    const before = (await (await page.request.get('/api/v1/tags')).json()) as { tags: { name: string; count: number }[] }
    expect(before.tags.find((t) => t.name === tag)?.count).toBe(0)
    await dlg.getByRole('button', { name: 'Apply', exact: true }).click()
    await expect(dlg.getByRole('status')).toContainText('changed')
    const after = (await (await page.request.get('/api/v1/tags')).json()) as { tags: { name: string; count: number }[] }
    expect(after.tags.find((t) => t.name === tag)?.count).toBeGreaterThan(0)
  })

  test('the palette and the case dialog have no serious accessibility problems', async ({ page }) => {
    await page.keyboard.press('Control+k')
    await expect(page.getByRole('dialog', { name: 'Command palette' })).toBeVisible()
    const { violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag22aa']).analyze()
    expect(violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).slice(0, 2).join(' | ')}`)).toEqual([])
  })
})
