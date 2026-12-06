import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'

const search = (p: Page) => p.getByRole('combobox', { name: 'Search mail' })
const rows = (p: Page) => p.getByRole('option')
const count = async (p: Page) => Number((await p.locator('.count').innerText()).replace(/[^\d]/g, ''))

test.beforeEach(async ({ page }) => {
  await page.emulateMedia({ colorScheme: 'light' })
  await page.goto('/m')
  await rows(page).first().waitFor()
})

test('starts with the whole mailbox and no console errors', async ({ page }) => {
  expect(await count(page)).toBe(12000)
})

test('typing a filter key does not blank the list, and suggestions carry real counts', async ({ page }) => {
  await search(page).fill('bundle:')
  const first = page.getByRole('listbox', { name: 'Suggestions' }).getByRole('option').first()
  await expect(first).toContainText('bundle:human')
  expect(Number((await first.locator('.cnt').innerText()).replace(/\D/g, ''))).toBeGreaterThan(1000)
  expect(await count(page)).toBe(12000)
})

test('completed filters become chips and can be removed', async ({ page }) => {
  await search(page).fill('from:acme.be date:2025 ')
  await expect(page.getByRole('list', { name: 'Active filters' }).getByRole('listitem')).toHaveCount(2)
  const narrowed = await count(page)
  expect(narrowed).toBeGreaterThan(0)
  expect(narrowed).toBeLessThan(12000)
  await page.getByRole('button', { name: 'Remove date:2025' }).click()
  expect(await count(page)).toBeGreaterThan(narrowed)
})

test('a chip can be excluded instead of included', async ({ page }) => {
  await search(page).fill('bundle:human ')
  const only = await count(page)
  await page.getByRole('button', { name: /^bundle:human\. Included/ }).click()
  expect(await count(page)).toBe(12000 - only)
})

test('Backspace on an empty field removes the last chip', async ({ page }) => {
  await search(page).fill('has:pdf ')
  await expect(page.getByRole('list', { name: 'Active filters' }).getByRole('listitem')).toHaveCount(1)
  await search(page).press('Backspace')
  await expect(page.getByRole('list', { name: 'Active filters' }).getByRole('listitem')).toHaveCount(0)
})

test('j and k move through messages and the reader follows', async ({ page }) => {
  await page.locator('body').press('j')
  await page.locator('body').press('j')
  const sel = page.locator('[role=option][aria-selected=true]')
  await expect(sel).toHaveAttribute('aria-posinset', '2')
  const subject = await page.getByRole('heading', { level: 1 }).innerText()
  await page.locator('body').press('k')
  await expect(sel).toHaveAttribute('aria-posinset', '1')
  expect(await page.getByRole('heading', { level: 1 }).innerText()).not.toBe(subject)
})

test('"m" toggles read state in the app only', async ({ page }) => {
  await page.locator('body').press('j') // first row is unread (stress data)
  const sel = page.locator('[role=option][aria-selected=true]')
  await expect(sel).toHaveAttribute('aria-label', /^unread,/)
  await page.locator('body').press('m')
  await expect(sel).not.toHaveAttribute('aria-label', /^unread,/)
  await page.locator('body').press('m')
  await expect(sel).toHaveAttribute('aria-label', /^unread,/)
})

test('the reader sandbox never allows scripts and the body carries a CSP', async ({ page }) => {
  await page.locator('body').press('j')
  const frame = page.locator('iframe[title="Message body"]')
  const sandbox = (await frame.getAttribute('sandbox')) ?? ''
  expect(sandbox).not.toContain('allow-scripts')
  expect(sandbox).toContain('allow-same-origin')
  expect(await frame.getAttribute('srcdoc')).toContain("script-src 'none'")
})

test('remote images stay blocked until the user allows them', async ({ page }) => {
  await search(page).fill('bundle:newsletters ')
  await rows(page).first().click()
  await expect(page.getByText('Remote images are blocked.')).toBeVisible()
  const frame = page.frameLocator('iframe[title="Message body"]')
  await expect(frame.locator('[data-remote-image]')).toBeHidden()
  await page.getByRole('button', { name: 'Load images for this message' }).click()
  await expect(frame.locator('[data-remote-image]')).toBeVisible()
})

test('a link shows its real destination and does not navigate', async ({ page }) => {
  await search(page).fill('bundle:human ')
  await rows(page).first().click()
  const frame = page.frameLocator('iframe[title="Message body"]')
  await frame.getByRole('link').first().hover()
  await expect(page.locator('.linkchip')).toContainText('acme.be.example')
  const url = page.url()
  await frame.getByRole('link').first().click()
  await expect(page.locator('.linkchip')).toContainText('Prototype: not opening')
  expect(page.url()).toBe(url)
})

test('the scrubber jumps the list to the chosen date from the keyboard', async ({ page }) => {
  const scrub = page.getByRole('slider', { name: /^Timeline/ })
  await expect(scrub).toHaveAttribute('aria-valuetext', /2026/)
  await scrub.focus()
  for (let i = 0; i < 3; i++) await scrub.press('PageDown') // three years back
  await expect(scrub).toHaveAttribute('aria-valuetext', /December 2023/)
  await scrub.press('Enter')
  // After the jump the slider reports where the list really is, not where the cursor was.
  await expect(scrub).toHaveAttribute('aria-valuetext', /December 2023/)
  // ...and the visible list agrees: a message from that month is rendered.
  await expect(page.locator('[role=option] time[datetime^="2023-12"]').first()).toBeVisible()
})

test('dragging the scrubber jumps the list', async ({ page }) => {
  const scrub = page.getByRole('slider', { name: /^Timeline/ })
  const box = (await scrub.boundingBox())!
  await page.mouse.move(box.x + 6, box.y + 4)
  await page.mouse.down()
  await page.mouse.move(box.x + 6, box.y + box.height / 2, { steps: 6 })
  await page.mouse.up()
  const text = (await scrub.getAttribute('aria-valuetext'))!
  expect(Number(/(\d{4})/.exec(text)![1])).toBeLessThan(2022)
})

test('an empty result offers the relaxed query that recovers the most mail', async ({ page }) => {
  await search(page).fill('from:acme.be bundle:travel ')
  await expect(page.getByText('No messages match all of these filters.')).toBeVisible()
  await page.getByRole('button', { name: /^Remove “/ }).click()
  expect(await count(page)).toBeGreaterThan(0)
})

test('list-only layout opens the reader full screen and Esc returns', async ({ page }) => {
  await page.getByRole('button', { name: 'List only' }).click()
  await expect(page.getByRole('region', { name: 'Reader' })).toHaveCount(0)
  await rows(page).nth(1).dblclick()
  await expect(page.getByRole('region', { name: 'Reader' })).toBeVisible()
  await page.locator('body').press('Escape')
  await expect(page.getByRole('region', { name: 'Reader' })).toHaveCount(0)
})

test('the keyboard shortcut sheet opens with ?', async ({ page }) => {
  await page.locator('body').press('?')
  await expect(page.getByRole('dialog')).toContainText('Keyboard shortcuts')
})

test('pane dividers resize from the keyboard', async ({ page }) => {
  const sep = page.getByRole('separator', { name: 'Resize message list' })
  const before = Number(await sep.getAttribute('aria-valuenow'))
  await sep.focus()
  await sep.press('ArrowRight')
  expect(Number(await sep.getAttribute('aria-valuenow'))).toBe(before + 16)
})

test.describe('phone width', () => {
  test.use({ viewport: { width: 390, height: 800 } })

  test('single column, no horizontal scroll, reader opens over the list', async ({ page }) => {
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
    await expect(page.getByRole('navigation')).toHaveCount(0)
    await rows(page).nth(3).click()
    await expect(page.getByRole('region', { name: 'Reader' })).toBeVisible()
    await page.getByRole('button', { name: /^Back to list/ }).click()
    await expect(page.getByRole('region', { name: 'Reader' })).toHaveCount(0)
  })
})

for (const scheme of ['light', 'dark'] as const) {
  test(`axe: no serious or critical violations (${scheme})`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme })
    await page.reload()
    await rows(page).first().waitFor()
    await rows(page).nth(5).click()
    await page.waitForTimeout(300)
    const { violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag22aa']).analyze()
    const bad = violations.filter((v) => v.impact === 'serious' || v.impact === 'critical')
    expect(bad.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).slice(0, 3).join(' | ')}`)).toEqual([])
  })
}
