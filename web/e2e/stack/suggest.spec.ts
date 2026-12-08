import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { signInAndConnect, signOutEverywhere } from './helpers'

// Real browser, real SPA, real backend, real index: the search box completes the term being typed (docs/spec/05 §7).
// The Totally Legit Bank message of the seed gives a sender whose name is known.

test.afterEach(async ({ page }) => {
  await signOutEverywhere(page)
})

async function waitForIndex(page: Page) {
  await expect
    .poll(async () => ((await (await page.request.get('/api/v1/sync')).json()) as { indexing: boolean }).indexing, { timeout: 120_000, intervals: [1_000] })
    .toBe(false)
}

const box = (page: Page) => page.getByRole('searchbox', { name: 'Search mail' })
const list = (page: Page) => page.getByRole('listbox', { name: 'Suggestions' })

test.describe('completing what is typed', () => {
  test.beforeEach(async ({ page }) => {
    await signInAndConnect(page, 'alice')
    await waitForIndex(page)
  })

  test('a field name is completed, then a sender with its count, and Enter takes the chosen one before it searches', async ({ page }) => {
    await box(page).click()
    await box(page).pressSequentially('fr')
    await expect(list(page).getByRole('option', { name: /^from:/ })).toBeVisible()
    await box(page).press('ArrowDown')
    await box(page).press('Enter')
    await expect(box(page)).toHaveValue('from:')

    await box(page).pressSequentially('secu')
    const sender = list(page).getByRole('option', { name: /security@legit-bank\.example/ })
    await expect(sender).toBeVisible()
    await expect(sender).toContainText(/\d/) // its count
    await box(page).press('ArrowDown')
    await box(page).press('Enter')
    await expect(box(page)).toHaveValue('from:security@legit-bank.example ')
    await expect(list(page)).toHaveCount(0) // taking a suggestion did not run the search

    await box(page).press('Enter')
    await expect(page.getByRole('heading', { name: 'Search results' })).toBeVisible()
    await expect(page.getByRole('option', { name: /Hostile HTML/ }).first()).toBeVisible()
  })

  test('Escape closes the list without leaving the box, and a quoted phrase is never completed', async ({ page }) => {
    await box(page).click()
    await box(page).pressSequentially('from:secu')
    await expect(list(page)).toBeVisible()
    await box(page).press('Escape')
    await expect(list(page)).toHaveCount(0)
    await expect(box(page)).toBeFocused()

    await box(page).fill('')
    await box(page).pressSequentially('subject:"fr')
    await page.waitForTimeout(400)
    await expect(list(page)).toHaveCount(0)
  })

  test('the suggestions have no serious accessibility problems', async ({ page }) => {
    await box(page).click()
    await box(page).pressSequentially('from:secu')
    await expect(list(page)).toBeVisible()
    const { violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag22aa']).analyze()
    expect(violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).slice(0, 2).join(' | ')}`)).toEqual([])
  })
})
