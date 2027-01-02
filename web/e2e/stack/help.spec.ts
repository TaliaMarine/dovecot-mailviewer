import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { signInAndConnect, signOutEverywhere } from './helpers'

// Real browser, real SPA, real backend, real index: the Help of the app (docs/help, read at build time) on alice's seeded mailbox. It
// opens from the button next to the search bar and from `?`, is read page by page, is filtered, runs a search from an example with
// "Try it", and is checked with axe on every page.

test.afterEach(async ({ page }) => {
  await signOutEverywhere(page)
})

async function waitForIndex(page: Page) {
  await expect
    .poll(async () => ((await (await page.request.get('/api/v1/sync')).json()) as { indexing: boolean }).indexing, { timeout: 120_000, intervals: [1_000] })
    .toBe(false)
}

const WCAG = ['wcag2a', 'wcag2aa', 'wcag22aa']
const box = (page: Page) => page.getByRole('searchbox', { name: 'Search mail' })
const help = (page: Page) => page.getByRole('dialog', { name: 'Help' })
const violations = (list: { id: string; impact?: string | null; nodes: { target: unknown[] }[] }[]) =>
  list.map((v) => `${v.id} (${v.impact}): ${v.nodes.map((n) => n.target.join(' ')).slice(0, 3).join(' | ')}`)

test.describe('help', () => {
  test.beforeEach(async ({ page }) => {
    await signInAndConnect(page, 'alice')
  })

  test('the button beside the search bar opens Help, which lists the pages and can be closed with Esc', async ({ page }) => {
    await page.getByRole('button', { name: 'Help', exact: true }).click()
    const dlg = help(page)
    await expect(dlg).toBeVisible()
    await expect(page).toHaveURL(/[?&]help=getting-started/)
    const index = dlg.getByRole('navigation', { name: 'Help pages' })
    for (const title of ['Getting started', 'The search language', 'Organizing your mail', 'Exports', 'Command palette and keyboard', 'Driving an AI with MCP', 'Privacy and safety', 'Troubleshooting']) {
      await expect(index.getByRole('button', { name: new RegExp(`^${title}`) })).toBeVisible()
    }
    await expect(dlg.getByRole('heading', { level: 3, name: 'Getting started' })).toBeFocused()
    await page.keyboard.press('Escape')
    await expect(dlg).toBeHidden()
    await expect(page).not.toHaveURL(/help=/)
    await expect(page.getByRole('button', { name: 'Help', exact: true })).toBeFocused()
  })

  test('? opens Help from the keyboard, except while typing, and the keyboard page is one click away', async ({ page }) => {
    await box(page).click()
    await page.keyboard.type('what?')
    await expect(help(page)).toBeHidden()
    await expect(box(page)).toHaveValue('what?')
    await box(page).fill('')
    await page.locator('body').click({ position: { x: 5, y: 300 } })
    await page.keyboard.press('?')
    await expect(help(page)).toBeVisible()
    await help(page).getByRole('button', { name: 'Keyboard shortcuts' }).first().click()
    await expect(help(page).getByRole('heading', { level: 3, name: 'Command palette and keyboard' })).toBeVisible()
    await expect(help(page).getByRole('heading', { name: 'Keyboard shortcuts', level: 4 })).toBeFocused()
    await expect(help(page).getByRole('cell', { name: 'open the command palette (works even while typing)' })).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(help(page)).toBeHidden()
  })

  test('a deep link opens the page and closing removes it from the address', async ({ page }) => {
    await page.goto('/m?help=search')
    const dlg = help(page)
    await expect(dlg.getByRole('heading', { level: 3, name: 'The search language' })).toBeVisible()
    await expect(dlg.getByRole('button', { name: /^The search language/ })).toHaveAttribute('aria-current', 'page')
    await dlg.getByRole('button', { name: /^Exports/ }).click()
    await expect(page).toHaveURL(/help=exports/)
    await dlg.getByRole('button', { name: 'Close Help' }).click()
    await expect(dlg).toBeHidden()
    await expect(page).not.toHaveURL(/help=/)
  })

  test('the filter looks through every page and marks the words', async ({ page }) => {
    await page.goto('/m?help=getting-started')
    const dlg = help(page)
    await dlg.getByRole('searchbox', { name: 'Filter the help pages' }).fill('undo_batch')
    const index = dlg.getByRole('navigation', { name: 'Help pages' })
    await expect(index.getByRole('button', { name: /^Driving an AI with MCP/ })).toBeVisible()
    await expect(dlg.getByText(/pages? mentions? that\./)).toBeVisible()
    await index.getByRole('button', { name: /^Driving an AI with MCP/ }).click()
    await expect(dlg.locator('mark').first()).toHaveText(/undo_batch/i)
    await dlg.getByRole('searchbox', { name: 'Filter the help pages' }).fill('zzzz nothing like this')
    await expect(dlg.getByText('No page mentions that.')).toBeVisible()
  })

  test('Try it closes Help and runs the example on the archive', async ({ page }) => {
    await waitForIndex(page)
    await page.goto('/m?help=search')
    const dlg = help(page)
    const row = dlg.getByRole('listitem').filter({ has: page.getByText('subject:invoice', { exact: true }) }).first()
    await expect(row.getByRole('button', { name: /^Copy/ })).toBeVisible()
    await row.getByRole('button', { name: /^Try it/ }).click()
    await expect(dlg).toBeHidden()
    await expect(box(page)).toHaveValue('subject:invoice')
    await expect(page).not.toHaveURL(/help=/)
    await expect(page).toHaveURL(/q=subject(%3A|:)invoice/)
    await expect(page.locator('.count')).toContainText(/\d+ results?|No|Searching/)
    await expect(page.getByRole('navigation', { name: 'Search filters' })).toBeVisible()
  })

  test('Copy puts the example on the clipboard', async ({ context, page }) => {
    await context.grantPermissions(['clipboard-read', 'clipboard-write'])
    await page.goto('/m?help=ai-agents')
    const dlg = help(page)
    const block = dlg.locator('.codeblock').filter({ hasText: 'You are helping me organise my email archive' })
    await block.getByRole('button', { name: /^Copy/ }).click()
    await expect(block.getByRole('button', { name: /^Copied/ })).toBeVisible()
    expect(await page.evaluate(() => navigator.clipboard.readText())).toContain('Step 2. Propose.')
  })

  test('a refused search offers Search help, which opens the errors of the search guide', async ({ page }) => {
    await box(page).fill('from:')
    await box(page).press('Enter')
    const refusal = page.getByRole('alert').filter({ hasText: 'needs a value after the colon' })
    await expect(refusal).toBeVisible()
    await refusal.getByRole('button', { name: 'Search help' }).click()
    const dlg = help(page)
    await expect(dlg.getByRole('heading', { level: 3, name: 'The search language' })).toBeVisible()
    await expect(dlg.getByRole('heading', { name: 'What is refused, and what to use instead' })).toBeFocused()
  })

  test('Connections links to the guide on using a token with an AI', async ({ page }) => {
    await page.getByRole('button', { name: /^Account menu for / }).click()
    await page.getByRole('button', { name: 'Connections' }).click()
    await page.getByRole('dialog', { name: 'Connections' }).getByRole('button', { name: 'How do I use a token with an AI?' }).click()
    await expect(help(page).getByRole('heading', { level: 3, name: 'Driving an AI with MCP' })).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(help(page)).toBeHidden()
    await expect(page.getByRole('dialog', { name: 'Connections' })).toBeVisible()
  })

  test('every page is free of accessibility problems', async ({ page }) => {
    test.setTimeout(180_000)
    await page.goto('/m?help=getting-started')
    const dlg = help(page)
    await expect(dlg).toBeVisible()
    const titles = await dlg.getByRole('navigation', { name: 'Help pages' }).locator('.name').allInnerTexts()
    expect(titles.length).toBeGreaterThanOrEqual(10)
    for (const title of titles) {
      await dlg.getByRole('navigation', { name: 'Help pages' }).getByRole('button', { name: new RegExp(`^${title}`) }).click()
      await expect(dlg.getByRole('heading', { level: 3, name: title })).toBeVisible()
      const result = await new AxeBuilder({ page }).withTags(WCAG).analyze()
      expect(violations(result.violations), title).toEqual([])
    }
    // Also with the filter on, which marks words in the page.
    await dlg.getByRole('searchbox', { name: 'Filter the help pages' }).fill('invoice')
    expect(violations((await new AxeBuilder({ page }).withTags(WCAG).analyze()).violations)).toEqual([])
  })

  test('a narrow screen gets a list of pages to choose from, and nothing spills sideways', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 800 })
    await page.goto('/m?help=search')
    const dlg = help(page)
    await expect(dlg.getByRole('navigation', { name: 'Help pages' })).toBeHidden()
    const pick = dlg.getByRole('combobox', { name: 'Page' })
    await expect(pick).toHaveValue('search')
    await pick.selectOption('organizing')
    await expect(dlg.getByRole('heading', { level: 3, name: 'Organizing your mail' })).toBeVisible()
    const overflow = await dlg.evaluate((d) => d.scrollWidth > d.clientWidth + 1 || document.documentElement.scrollWidth > window.innerWidth + 1)
    expect(overflow).toBe(false)
    expect(violations((await new AxeBuilder({ page }).withTags(WCAG).analyze()).violations)).toEqual([])
    await dlg.getByRole('button', { name: 'Close Help' }).click()
    await expect(dlg).toBeHidden()
  })
})
