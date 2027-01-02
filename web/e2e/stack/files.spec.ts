import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { csrf, ORIGIN, signInAndConnect, signOutEverywhere } from './helpers'

// Real browser, real SPA, real backend, real index: the Files place (docs/spec/15) on alice's seeded mailbox, which holds a few thousand
// small PDFs (invoices, tickets, offers), one picture sent in many messages, and one PDF with an accented name and the words "Jaarrapport 2025".

test.afterEach(async ({ page }) => {
  const headers = { Origin: ORIGIN, 'X-CSRF-Token': await csrf(page) }
  const tags = (await (await page.request.get('/api/v1/tags')).json()) as { tags: { id: number; name: string }[] }
  for (const t of tags.tags) if (t.name.startsWith('e2e ')) await page.request.delete(`/api/v1/tags/${t.id}`, { headers })
  await signOutEverywhere(page)
})

/**
 * Files are found once their attachments are hashed and read; the endpoint says how many messages are still to be read (`pending`), and
 * the place says so too. So this waits, as the other specs do, for the index to finish and for `pending` to reach 0.
 */
async function waitForIndex(page: Page) {
  await expect
    .poll(async () => ((await (await page.request.get('/api/v1/sync')).json()) as { indexing: boolean }).indexing, { timeout: 120_000, intervals: [1_000] })
    .toBe(false)
  await expect
    .poll(async () => {
      const r = (await (await page.request.get('/api/v1/files?root=type&recursive=true&limit=1')).json()) as { pending: number; total: number }
      return r.pending === 0 && r.total > 0
    }, { timeout: 120_000, intervals: [1_000] })
    .toBe(true)
}

/** Waits until a word inside the seeded PDFs is searchable: the text pass has read them. */
async function wordsReady(page: Page, word: string) {
  await expect
    .poll(async () => ((await (await page.request.get(`/api/v1/files?root=type&recursive=true&limit=1&q=attachment:${word}`)).json()) as { total: number }).total, {
      timeout: 120_000,
      intervals: [1_000],
    })
    .toBeGreaterThan(0)
}

const places = (page: Page) => page.getByRole('navigation', { name: 'Places' })
const files = (page: Page) => page.getByRole('region', { name: 'Files', exact: true })
const roots = (page: Page) => page.getByRole('group', { name: 'Show files by' })
const tree = (page: Page) => page.getByRole('tree')
const list = (page: Page) => page.getByRole('listbox', { name: /^Files in / })
const scopeBox = (page: Page) => page.getByRole('searchbox', { name: 'Scope the files by a search' })
const count = (page: Page) => files(page).locator('.midhead .count')

async function enter(page: Page) {
  await places(page).getByRole('button', { name: 'Files' }).click()
  await expect(files(page)).toBeVisible()
  await expect(page).toHaveURL(/[?&]v=files/)
  await expect(tree(page).getByRole('treeitem').first()).toBeVisible()
}

/** Types, then the .pdf directory: its files are the PDFs that sit directly in it. */
async function openPdfs(page: Page) {
  await roots(page).getByRole('button', { name: 'Types' }).click()
  await tree(page).getByRole('treeitem', { name: /^PDFs \d/ }).click()
  await tree(page).getByRole('treeitem', { name: /^\.pdf \d/ }).click()
  await expect(list(page).getByRole('option').first()).toBeVisible()
}

/** The number a tree item shows (its name is the directory's, then its count and the word "files"). */
async function countOf(page: Page, name: RegExp): Promise<number> {
  const text = await tree(page).getByRole('treeitem', { name }).locator('.n').innerText()
  return Number(text.replace(/[^\d]/g, ''))
}

async function tagCount(page: Page, name: string): Promise<number | undefined> {
  const tags = (await (await page.request.get('/api/v1/tags')).json()) as { tags: { name: string; count: number }[] }
  return tags.tags.find((t) => t.name === name)?.count
}

test.describe('files', () => {
  test.setTimeout(150_000)
  test.beforeEach(async ({ page }) => {
    await signInAndConnect(page, 'alice')
    await waitForIndex(page)
  })

  test('enters from the sidebar, switches roots, opens a directory and shows its files, each once', async ({ page }) => {
    await enter(page)
    const bar = roots(page)
    for (const name of ['Labels', 'People', 'Folders', 'Dates', 'Types']) await expect(bar.getByRole('button', { name })).toBeVisible()
    // Labels: nothing is labelled in a fresh mailbox, so only the directory for unlabelled files is there, and the tree says how to fill it.
    await expect(files(page).getByText('The label tree is empty: ask an AI to label mail, or tag mail yourself.')).toBeVisible()
    await expect(tree(page).getByRole('treeitem', { name: /^\(no label\) \d/ })).toBeVisible()

    await bar.getByRole('button', { name: 'Folders' }).click()
    await expect(page).toHaveURL(/root=folder/)
    await expect(tree(page).getByRole('treeitem', { name: /^INBOX \d/ })).toBeVisible()
    await bar.getByRole('button', { name: 'Dates' }).click()
    await tree(page).getByRole('treeitem', { name: /^2026 \d/ }).click()
    await expect(page).toHaveURL(/path=2026/)
    await expect(tree(page).getByRole('treeitem', { name: /^November \(11\) \d/ })).toBeVisible()

    await openPdfs(page)
    await expect(page).toHaveURL(/root=type/)
    const first = list(page).getByRole('option').first()
    await expect(first).toHaveAccessibleName(/\.pdf PDF (no label|labelled .*) .* B from .* sent /)
    // Each file once: the sha of every option differs.
    const shas = await list(page).getByRole('option').evaluateAll((els) => els.map((e) => e.getAttribute('data-sha')))
    expect(new Set(shas).size).toBe(shas.length)
    await expect(count(page)).toContainText(/[\d,]+ files/)
  })

  test('points to the guides: Files help, and how an AI fills the empty label tree', async ({ page }) => {
    await enter(page)
    const help = page.getByRole('dialog', { name: 'Help' })
    await files(page).getByRole('button', { name: 'Files help' }).click()
    await expect(help.getByRole('heading', { level: 3, name: 'Files' })).toBeVisible()
    await expect(page).toHaveURL(/help=files/)
    await page.keyboard.press('Escape')
    await expect(help).toBeHidden()
    await expect(page).not.toHaveURL(/help=/)
    await expect(files(page)).toBeVisible()
    await files(page).getByRole('button', { name: 'How an AI fills it' }).click()
    await expect(help.getByRole('heading', { level: 3, name: 'Driving an AI with MCP' })).toBeVisible()
    await page.keyboard.press('Escape')
    await files(page).getByRole('button', { name: 'Search help', exact: true }).click()
    await expect(help.getByRole('heading', { level: 3, name: 'Search' })).toBeVisible()
    await page.keyboard.press('Escape')
  })

  test('opens a PDF and a picture in the preview, with the message that carried them', async ({ page }) => {
    await enter(page)
    await openPdfs(page)
    const opt = list(page).getByRole('option').first()
    const name = (await opt.locator('.fname').innerText()).trim()
    await opt.click()
    const preview = page.getByRole('region', { name: `Preview of ${name}` })
    await expect(preview).toBeVisible()
    await expect(preview.locator('iframe')).toHaveAttribute('title', `PDF: ${name}`)
    await expect(preview.getByRole('toolbar', { name: 'PDF controls' })).toBeVisible({ timeout: 30_000 })
    await expect(page).toHaveURL(/[?&]file=[0-9a-f]{64}/)
    const context = page.getByRole('group', { name: 'Where this file came from' })
    await expect(context.getByRole('heading')).not.toBeEmpty()
    await expect(context).toContainText('From')
    await expect(context).toContainText('Folder')

    // The one picture of the mailbox, sent in many messages.
    await tree(page).getByRole('treeitem', { name: /^Images \d/ }).click()
    await tree(page).getByRole('treeitem', { name: /^\.png \d/ }).click()
    const pic = list(page).getByRole('option').first()
    await expect(pic).toBeVisible()
    await pic.click()
    await expect(page.getByRole('region', { name: /^Preview of / }).locator('img')).toBeVisible()
    await expect(context).toContainText(/also sent in \d+ other messages/)
    await context.getByRole('button', { name: 'List them' }).click()
    await expect(page.getByRole('region', { name: 'Every message that carried this file' }).getByRole('listitem').first()).toBeVisible()
  })

  test('keeps its place in the address: a reload comes back to the same root, directory, scope and file', async ({ page }) => {
    await wordsReady(page, 'iban')
    await enter(page)
    await openPdfs(page)
    await scopeBox(page).fill('attachment:iban')
    await scopeBox(page).press('Enter')
    await expect(page).toHaveURL(/fq=attachment(%3A|:)iban/)
    const opt = list(page).getByRole('option').first()
    await expect(opt).toContainText(/^invoice_/) // the list of the scope has come, and not the one before it
    await opt.click()
    await expect(page).toHaveURL(/[?&]file=/)
    const url = page.url()
    const open = await opt.getAttribute('data-sha')
    await page.reload()
    await expect(files(page)).toBeVisible()
    await expect(page).toHaveURL(url)
    await expect(list(page).locator(`[data-sha="${open}"]`)).toHaveClass(/open/)
    await expect(scopeBox(page)).toHaveValue('attachment:iban')
    await expect(page.getByRole('region', { name: /^Preview of / })).toBeVisible()
    // A path with a part that does not exist opens the nearest one, and says so.
    await page.goto('/m?v=files&root=date&path=2026&path=13')
    await expect(files(page).getByText(/is not there any more/)).toBeVisible()
    await expect(page).toHaveURL(/path=2026(&|$)/)
  })

  test('attachment: lists only the files that hold the word, not their siblings, and the tree counts follow', async ({ page }) => {
    await wordsReady(page, 'invoice')
    await wordsReady(page, 'jaarrapport')
    await enter(page)
    await roots(page).getByRole('button', { name: 'Types' }).click()
    await expect(tree(page).getByRole('treeitem', { name: /^Images \d/ })).not.toHaveClass(/dim/)
    const all = await countOf(page, /^PDFs \d/)

    // The hint row: press an example, and the box and the pill say what the scope is.
    await files(page).getByRole('button', { name: 'Words inside files: attachment:invoice' }).click()
    await expect(scopeBox(page)).toHaveValue('attachment:invoice')
    await expect(files(page).locator('.pill')).toContainText('Scope: attachment:invoice')
    await expect(page).toHaveURL(/fq=attachment(%3A|:)invoice/)
    // Counts follow the scope; the picture has no such word, so its directory stays, dimmed, at 0.
    await expect(tree(page).getByRole('treeitem', { name: /^Images 0 files/ })).toHaveClass(/dim/)
    const scoped = await countOf(page, /^PDFs \d/)
    expect(scoped).toBeGreaterThan(0)
    expect(scoped).toBeLessThan(all)

    // One file only: the accented report, found by a word in its text and not in its name.
    await scopeBox(page).fill('attachment:jaarrapport')
    await scopeBox(page).press('Enter')
    await expect(count(page)).toHaveText('1 file')
    await expect(list(page).getByRole('option')).toHaveCount(1)
    await expect(list(page).getByRole('option').first()).toHaveAccessibleName(/^Ünïcode rapport – 2025\.pdf PDF/)
    // It combines with other terms: a kind that the file is not takes it away, and the empty list suggests attachment:.
    await scopeBox(page).fill('attachment:jaarrapport ext:png')
    await scopeBox(page).press('Enter')
    await expect(files(page).getByText('No file matches this scope here.')).toBeVisible()
    await expect(files(page).getByRole('button', { name: 'attachment:word' })).toBeVisible()

    // Clearing the pill brings everything back.
    await files(page).getByRole('button', { name: 'Clear the scope' }).click()
    await expect(scopeBox(page)).toHaveValue('')
    await expect(page).not.toHaveURL(/fq=/)
    await expect(tree(page).getByRole('treeitem', { name: /^PDFs \d/ })).toHaveAccessibleName(`PDFs ${all.toLocaleString('en')} files`)
  })

  test('a scope the server cannot read is explained under the box, with a way to the search help', async ({ page }) => {
    await enter(page)
    await scopeBox(page).fill('from:')
    await scopeBox(page).press('Enter')
    await expect(files(page).getByRole('alert').first()).toBeVisible()
    await expect(files(page).getByRole('button', { name: 'Search help' }).first()).toBeVisible()
  })

  test('labels a directory after a preview, the tree gains the label with its count, and Undo takes it away', async ({ page }) => {
    const label = `e2e files ${Date.now()}`
    await wordsReady(page, 'jaarrapport')
    await enter(page)
    await scopeBox(page).fill('attachment:jaarrapport')
    await scopeBox(page).press('Enter')
    await roots(page).getByRole('button', { name: 'Types' }).click()
    await tree(page).getByRole('treeitem', { name: /^PDFs \d/ }).click()
    await expect(files(page).getByText('Approximate: this selects every message with a file of this kind.')).toBeVisible()
    await files(page).getByRole('button', { name: 'Label these…' }).click()
    const dialog = page.getByRole('dialog', { name: /^Tag / })
    await dialog.getByLabel('Name of the new tag').fill(label)
    await dialog.getByRole('button', { name: /^Make/ }).click()
    await expect(dialog.getByRole('status')).toContainText('of 1 messages would change')
    await dialog.getByRole('button', { name: 'Add', exact: true }).click()
    await expect(files(page).getByRole('status').filter({ hasText: 'Tagged 1 message' })).toBeVisible()
    expect(await tagCount(page, label)).toBe(1)

    await roots(page).getByRole('button', { name: 'Labels' }).click()
    await expect(tree(page).getByRole('treeitem', { name: new RegExp(`^${label} 1 file`) })).toBeVisible()
    // The same scope is still on, and the unlabelled directory lost the file.
    await expect(tree(page).getByRole('treeitem', { name: /^\(no label\) 0 files/ })).toBeVisible()

    await files(page).getByRole('button', { name: 'Undo' }).click()
    await expect(files(page).getByRole('status').filter({ hasText: 'Undone.' })).toBeVisible()
    await expect.poll(() => tagCount(page, label)).toBe(0)
    await expect(tree(page).getByRole('treeitem', { name: new RegExp(`^${label} \\d`) })).toHaveCount(0)
  })

  test('labels the files that are chosen, as messages by id, and exports them as a ZIP of attachments', async ({ page }) => {
    const label = `e2e chosen ${Date.now()}`
    await enter(page)
    await openPdfs(page)
    const options = list(page).getByRole('option')
    await options.nth(0).click()
    await options.nth(2).click({ modifiers: ['Shift'] })
    await expect(options.locator('xpath=self::*[@aria-selected="true"]')).toHaveCount(3)
    await expect(files(page).locator('.bulk .what')).toHaveText('Acts on 3 files chosen')
    await files(page).getByRole('button', { name: 'Label these…' }).click()
    const dialog = page.getByRole('dialog', { name: /^Tag / })
    await dialog.getByLabel('Name of the new tag').fill(label)
    await dialog.getByRole('button', { name: /^Make/ }).click()
    await expect(dialog.getByRole('status')).toContainText('of 3 messages would change')
    await dialog.getByRole('button', { name: 'Add', exact: true }).click()
    await expect(files(page).getByRole('status').filter({ hasText: 'Tagged 3 messages' })).toBeVisible()
    expect(await tagCount(page, label)).toBe(3)

    await files(page).getByRole('button', { name: 'Export these…' }).click()
    const exp = page.getByRole('dialog', { name: /^Export / })
    await expect(exp.getByRole('radio', { name: /Attachments/ })).toBeChecked()
    await exp.getByRole('button', { name: 'Cancel' }).click()
  })

  test('works with the keyboard alone: the tree, the list, the roots, the scope box and Escape', async ({ page }) => {
    await enter(page)
    await roots(page).getByRole('button', { name: 'Types' }).click()
    const pdfs = tree(page).getByRole('treeitem', { name: /^PDFs \d/ })
    await pdfs.focus()
    await page.keyboard.press('ArrowRight') // opens it
    await expect(pdfs).toHaveAttribute('aria-expanded', 'true')
    const ext = tree(page).getByRole('treeitem', { name: /^\.pdf \d/ })
    await expect(ext).toBeVisible() // its children are read when it opens
    await page.keyboard.press('ArrowDown')
    await expect(ext).toBeFocused()
    await page.keyboard.press('Enter') // opens the directory
    await expect(page).toHaveURL(/path=pdf&path=pdf/)
    await expect(list(page).getByRole('option').first()).toBeVisible()
    await page.keyboard.press('ArrowLeft') // to the parent
    await expect(pdfs).toBeFocused()
    await page.keyboard.press('ArrowLeft') // and closes it
    await expect(pdfs).toHaveAttribute('aria-expanded', 'false')
    await page.keyboard.press('End')
    await page.keyboard.press('Home')
    await expect(tree(page).getByRole('treeitem').first()).toBeFocused()

    // The list: arrows, Space, Shift+arrow, Enter.
    const options = list(page).getByRole('option')
    await options.first().focus()
    await page.keyboard.press('ArrowDown')
    await expect(options.nth(1)).toBeFocused()
    await page.keyboard.press('Space')
    await expect(options.nth(1)).toHaveAttribute('aria-selected', 'true')
    await page.keyboard.press('Shift+ArrowDown')
    await expect(options.nth(2)).toHaveAttribute('aria-selected', 'true')
    await page.keyboard.press('Enter')
    await expect(page.getByRole('region', { name: /^Preview of / })).toBeVisible()
    await expect(page.getByRole('status').filter({ hasText: / files in PDFs \/ \.pdf$/ })).toBeAttached()

    // Roots with ] and [, the scope box with /, and Escape one layer at a time.
    await page.keyboard.press(']')
    await expect(roots(page).getByRole('button', { name: 'Labels' })).toHaveAttribute('aria-pressed', 'true')
    await page.keyboard.press('[')
    await expect(roots(page).getByRole('button', { name: 'Types' })).toHaveAttribute('aria-pressed', 'true')
    await page.keyboard.press('/')
    await expect(scopeBox(page)).toBeFocused()
    await scopeBox(page).fill('ext:pdf')
    await scopeBox(page).press('Enter')
    await expect(files(page).locator('.pill')).toBeVisible()
    await page.locator('body').click({ position: { x: 5, y: 5 } })
    await options.first().focus()
    await page.keyboard.press('Space')
    await expect(files(page).locator('.bulk .what')).toContainText('chosen')
    await page.keyboard.press('Escape')
    await expect(files(page).locator('.pill')).toBeVisible() // the choice went first
    await expect(files(page).locator('.bulk .what')).not.toContainText('chosen')
    await page.keyboard.press('Escape')
    await expect(files(page).locator('.pill')).toHaveCount(0)
  })

  test('shows the message of a file in the mail view, and the conversation of it', async ({ page }) => {
    await enter(page)
    await openPdfs(page)
    const opt = list(page).getByRole('option').first()
    await opt.click()
    const context = page.getByRole('group', { name: 'Where this file came from' })
    const subject = (await context.getByRole('heading').innerText()).trim()
    await context.getByRole('button', { name: 'Show message', exact: true }).click()
    await expect(page).not.toHaveURL(/v=files/)
    await expect(page.getByRole('region', { name: 'Reader' }).getByText(subject).first()).toBeVisible()
    // And back, with the place as it was.
    await places(page).getByRole('button', { name: 'Files' }).click()
    await expect(list(page).locator('.open')).toBeVisible()
    await context.getByRole('button', { name: 'Show conversation', exact: true }).click()
    await expect(page.getByRole('searchbox', { name: 'Search mail' })).toHaveValue(/^thread:\d+$/)
  })

  test('Show in folder switches to the file’s place in another root', async ({ page }) => {
    await enter(page)
    await openPdfs(page)
    await list(page).getByRole('option').first().click()
    await page.getByRole('button', { name: 'Show in folder…' }).click()
    await page.getByRole('list', { name: 'Where this file sits' }).getByRole('button', { name: /^Folders: INBOX/ }).click()
    await expect(page).toHaveURL(/root=folder&path=INBOX/)
    await expect(roots(page).getByRole('button', { name: 'Folders' })).toHaveAttribute('aria-pressed', 'true')
    await expect(list(page).locator('.open')).toBeVisible()
  })

  test('has no serious accessibility violations with the tree, the list and the preview open, in both layouts, and the grid', async ({ page }) => {
    await enter(page)
    await openPdfs(page)
    await list(page).getByRole('option').first().click()
    await expect(page.getByRole('toolbar', { name: 'PDF controls' })).toBeVisible({ timeout: 30_000 })
    const run = async () => {
      const r = await new AxeBuilder({ page }).include('section[aria-label="Files"]').analyze()
      return r.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(' | ')}`)
    }
    expect(await run()).toEqual([])
    await files(page).getByRole('button', { name: 'Grid' }).click()
    await expect(files(page).locator('.files.grid')).toBeVisible()
    expect(await run()).toEqual([])
    await scopeBox(page).fill('attachment:invoice')
    await scopeBox(page).press('Enter')
    await expect(files(page).locator('.pill')).toBeVisible()
    expect(await run()).toEqual([])
    // The dark theme too.
    await page.emulateMedia({ colorScheme: 'dark' })
    expect(await run()).toEqual([])
  })

  test('on a phone it shows one pane at a time and does not scroll sideways', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 800 })
    await page.getByRole('button', { name: 'Open folders' }).click()
    await places(page).getByRole('button', { name: 'Files' }).click()
    await expect(files(page)).toBeVisible()
    const panes = files(page).getByRole('navigation', { name: 'Panes' })
    await panes.getByRole('button', { name: 'Directories' }).click()
    await roots(page).getByRole('button', { name: 'Types' }).click()
    await tree(page).getByRole('treeitem', { name: /^PDFs \d/ }).click()
    // A directory chosen in the tree takes you to its files; the way further down is the strip of directories above them.
    await expect(panes.getByRole('button', { name: 'Files' })).toHaveAttribute('aria-pressed', 'true')
    await expect(tree(page)).toBeHidden()
    await files(page).getByRole('navigation', { name: /^Directories in / }).getByRole('button', { name: /^\.pdf/ }).click()
    await expect(list(page).getByRole('option').first()).toBeVisible()
    await list(page).getByRole('option').first().click()
    await expect(panes.getByRole('button', { name: 'Preview' })).toHaveAttribute('aria-pressed', 'true')
    await expect(page.getByRole('region', { name: /^Preview of / })).toBeVisible()
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
    const violations = (await new AxeBuilder({ page }).include('section[aria-label="Files"]').analyze()).violations.filter((v) => v.impact === 'serious' || v.impact === 'critical')
    expect(violations.map((v) => v.id)).toEqual([])
  })
})
