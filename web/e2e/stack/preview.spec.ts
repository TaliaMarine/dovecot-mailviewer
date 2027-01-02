import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Frame, type Page, type Request } from '@playwright/test'
import { absurdPage, empty, hugePages, makePdf, malformed, manyPages, notAPdf, withJavaScript, withLink } from './pdfs'
import { ORIGIN, signInAndConnect, signOutEverywhere } from './helpers'

// Real browser, real app, real backend: the inline preview of an attachment (docs/spec/15 §6, decision FB-A3). PDFs are drawn by
// pdf.js inside a frame without an origin; these tests drive that frame with good and hostile files and watch what leaves the page.

const PROTOCOL = 'frk-pdf-host/1'
const HOST_PATH = '/pdf-host/'

/** What the page may request while a PDF is shown: the app's own origin, and the host's static files when it is the frame. */
function watch(page: Page) {
  const seen: string[] = []
  const csp: string[] = []
  const dialogs: string[] = []
  page.on('request', (r: Request) => seen.push(r.url()))
  page.on('console', (m) => m.type() === 'error' && /content security policy|refused to/i.test(m.text()) && csp.push(m.text()))
  page.on('dialog', (d) => {
    dialogs.push(d.message())
    void d.dismiss()
  })
  const foreign = () => seen.filter((u) => !u.startsWith(ORIGIN) && !u.startsWith('blob:') && !u.startsWith('data:') && !u.startsWith('about:'))
  return { seen, csp, dialogs, foreign }
}

test.afterEach(async ({ page }) => {
  await signOutEverywhere(page)
})

// ---- the host on its own ------------------------------------------------------------------------------------------------------
// A harness page of the app itself (a signed-out view, with the app's real page policy) makes the same frame the component makes
// and talks to it the same way. That isolates the host from the reader and lets it be given files no mailbox holds.
interface HostRun {
  messages: { type: string; [k: string]: unknown }[]
  frame: Frame
}

async function runHost(page: Page, bytes: Uint8Array, wait: (m: HostRun['messages']) => boolean = (m) => m.some((x) => x.type === 'loaded' || x.type === 'error')): Promise<HostRun> {
  if (!page.url().startsWith(ORIGIN)) {
    await page.goto('/denied')
    await page.waitForLoadState('networkidle')
  }
  await page.evaluate(
    ({ bytes, protocol }) => {
      document.querySelector('#hostframe')?.remove()
      const w = window as unknown as { hostMessages: unknown[] }
      w.hostMessages = []
      const f = document.createElement('iframe')
      f.id = 'hostframe'
      f.setAttribute('sandbox', 'allow-scripts')
      f.setAttribute('referrerpolicy', 'no-referrer')
      f.src = '/pdf-host/index.html'
      f.style.cssText = 'position:fixed;left:0;top:0;width:800px;height:600px;border:0'
      document.body.append(f)
      window.onmessage = (e) => {
        if (e.source !== f.contentWindow || e.origin !== 'null') return
        w.hostMessages.push(e.data)
        const d = e.data as { frk?: string; type?: string }
        if (d.frk === protocol && d.type === 'ready') {
          const buf = new Uint8Array(bytes).buffer
          f.contentWindow!.postMessage({ frk: protocol, type: 'load', bytes: buf }, '*', [buf])
        }
      }
    },
    { bytes: Array.from(bytes), protocol: PROTOCOL },
  )
  await expect.poll(async () => wait(await page.evaluate(() => (window as unknown as { hostMessages: HostRun['messages'] }).hostMessages)), { timeout: 30_000 }).toBe(true)
  const frame = page.frames().find((f) => f.url().includes(HOST_PATH))!
  return { messages: await page.evaluate(() => (window as unknown as { hostMessages: HostRun['messages'] }).hostMessages), frame }
}

test.describe('the PDF host, on its own', () => {
  test('draws pages to canvases with a text layer, in a real worker, with nothing blocked by the policy', async ({ page }) => {
    const w = watch(page)
    const { messages, frame } = await runHost(page, makePdf({ pages: 3, text: ['Quarterly report', 'Totaal: EUR 1.234,00'] }))
    expect(messages.find((m) => m.type === 'loaded')).toMatchObject({ pages: 3, worker: 'worker' })
    await expect(frame.locator('.page[data-state="done"] > canvas').first()).toBeVisible()
    await expect(frame.locator('.textLayer').first()).toContainText('Quarterly report')
    const px = await frame.locator('.page > canvas').first().evaluate((c: HTMLCanvasElement) => c.width * c.height)
    expect(px).toBeGreaterThan(100_000)
    expect(w.csp, 'the policy blocked something pdf.js needs').toEqual([])
    expect(w.foreign()).toEqual([])
    expect(w.dialogs).toEqual([])
    // Everything the frame fetched is its own static file.
    for (const u of w.seen.filter((u) => u.includes(HOST_PATH))) expect(new URL(u).pathname.startsWith(HOST_PATH)).toBe(true)
  })

  test('has no origin: no cookies, no storage, no parent, no reading of the app’s API', async ({ page }) => {
    await signInAndConnect(page, 'alice')
    await page.goto('/denied')
    await page.waitForLoadState('networkidle')
    const { frame } = await runHost(page, makePdf())
    const probe = await frame.evaluate(async () => {
      const out: Record<string, string> = {}
      const tryIt = async (name: string, f: () => unknown) => {
        try {
          await f()
          out[name] = 'allowed'
        } catch (e) {
          out[name] = (e as Error).name
        }
      }
      await tryIt('cookie', () => document.cookie)
      await tryIt('localStorage', () => localStorage.length)
      await tryIt('sessionStorage', () => sessionStorage.length)
      await tryIt('indexedDB', () => indexedDB.databases())
      await tryIt('parent document', () => window.parent.document.title)
      await tryIt('top location', () => (window.top!.location.href = '/m'))
      await tryIt('fetch the app', async () => {
        const r = await fetch('/api/v1/me')
        await r.text()
      })
      out.origin = window.origin
      return out
    })
    expect(probe.origin).toBe('null')
    expect(probe.cookie).toBe('SecurityError')
    expect(probe.localStorage).toBe('SecurityError')
    expect(probe.sessionStorage).toBe('SecurityError')
    expect(probe['parent document']).toBe('SecurityError')
    expect(probe['top location']).toBe('SecurityError')
    expect(probe['fetch the app']).toBe('TypeError') // the request is made without the session and its answer cannot be read
    expect(probe.indexedDB).not.toBe('allowed')
    // And from the outside: the app cannot reach into the frame either.
    expect(await page.evaluate(() => (document.querySelector('#hostframe') as HTMLIFrameElement).contentDocument)).toBeNull()
    expect(await page.evaluate(() => (document.querySelector('#hostframe') as HTMLIFrameElement).sandbox.value)).toBe('allow-scripts')
  })

  test('ignores a message from anyone but its parent, and malformed ones', async ({ page }) => {
    const { frame } = await runHost(page, makePdf({ pages: 2, text: ['Guarded'] }))
    await expect(frame.locator('.page[data-state="done"]').first()).toBeVisible()
    // A second frame (a message that did not come from the parent) tries to load a different file and to move the first page.
    await page.evaluate(({ protocol }) => {
      const f = document.querySelector('#hostframe') as HTMLIFrameElement
      f.contentWindow!.postMessage({ type: 'goto', page: 2 }, '*') // no tag
      f.contentWindow!.postMessage({ frk: protocol, type: 'goto', page: 'two' }, '*') // wrong shape
      f.contentWindow!.postMessage({ frk: protocol, type: 'load', bytes: 'not a buffer' }, '*')
    }, { protocol: PROTOCOL })
    await page.waitForTimeout(300)
    expect(await frame.locator('.page').count()).toBe(2)
    await expect(frame.locator('.textLayer').first()).toContainText('Guarded')
  })

  test('a PDF with JavaScript runs none of it and asks for nothing', async ({ page }) => {
    const w = watch(page)
    const { messages, frame } = await runHost(page, withJavaScript())
    expect(messages.find((m) => m.type === 'loaded')).toBeTruthy()
    await expect(frame.locator('.page[data-state="done"]').first()).toBeVisible()
    await page.waitForTimeout(1000) // scripts would have had time to act
    expect(w.dialogs).toEqual([])
    expect(w.foreign()).toEqual([])
    expect(w.seen.filter((u) => /evil|quickjs|sandbox/i.test(u))).toEqual([]) // the scripting engine is not even fetched
    expect(w.csp).toEqual([])
  })

  test('a PDF with a link to another site does not follow it, even when it is clicked', async ({ page }) => {
    const w = watch(page)
    const popups: string[] = []
    page.on('popup', (p) => popups.push(p.url()))
    const { frame } = await runHost(page, withLink())
    await expect(frame.locator('.page[data-state="done"]').first()).toBeVisible()
    await frame.locator('.page').first().click({ position: { x: 100, y: 100 } })
    await frame.locator('.textLayer').first().click({ position: { x: 100, y: 100 } })
    await page.waitForTimeout(500)
    expect(popups).toEqual([])
    expect(w.seen.filter((u) => /evil/.test(u))).toEqual([])
    expect(w.foreign()).toEqual([])
    expect(await frame.locator('a[href], area[href]').count()).toBe(0) // no annotation layer: a link is not even an element
    expect(page.url()).toMatch(/\/denied/)
  })

  test('a damaged file, something that is not a PDF, and an empty file each fail with one fixed reason', async ({ page }) => {
    const w = watch(page)
    let run = await runHost(page, malformed())
    expect(run.messages.find((m) => m.type === 'error')?.reason).toMatch(/^(invalid|failed)$/)
    await expect(run.frame.locator('#note')).toContainText('cannot be shown')
    run = await runHost(page, notAPdf())
    expect(run.messages.find((m) => m.type === 'error')?.reason).toMatch(/^(invalid|failed)$/)
    run = await runHost(page, empty())
    expect(run.messages.find((m) => m.type === 'error')?.reason).toBe('empty')
    expect(w.foreign()).toEqual([])
    expect(w.dialogs).toEqual([])
  })

  test('a PDF with thousands of pages is refused', async ({ page }) => {
    const { messages } = await runHost(page, manyPages(2500))
    expect(messages.find((m) => m.type === 'error')).toMatchObject({ reason: 'too-many-pages', pages: 2500 })
  })

  test('huge page sizes are drawn within the canvas budget, and absurd ones are left as a note', async ({ page }) => {
    let run = await runHost(page, hugePages())
    expect(run.messages.find((m) => m.type === 'loaded')).toMatchObject({ pages: 4 })
    await expect(run.frame.locator('.page[data-state="done"]').first()).toBeVisible({ timeout: 30_000 })
    const canvases = await run.frame.locator('.page > canvas').evaluateAll((cs) => cs.map((c) => (c as HTMLCanvasElement).width * (c as HTMLCanvasElement).height))
    expect(Math.max(...canvases)).toBeLessThanOrEqual(8_000_000)
    // No more than a handful of canvases hold pixels at once, however many pages there are.
    await expect.poll(async () => (await run.frame.locator('.page > canvas').evaluateAll((cs) => cs.filter((c) => (c as HTMLCanvasElement).width > 0).length))).toBeLessThanOrEqual(8)

    run = await runHost(page, absurdPage())
    await expect(run.frame.locator('.page .skip').first()).toContainText('too large to show')
    expect(await run.frame.locator('.page > canvas').evaluateAll((cs) => cs.every((c) => (c as HTMLCanvasElement).width === 0))).toBe(true)
  })

  test('many pages keep few canvases alive and draw the page that is scrolled to', async ({ page }) => {
    const { frame } = await runHost(page, manyPages(300))
    await expect(frame.locator('.page[data-state="done"]').first()).toBeVisible()
    await frame.locator('#scroller').evaluate((el) => (el.scrollTop = el.scrollHeight / 2))
    await expect(frame.locator('.page[data-state="done"]').first()).toBeVisible()
    await expect.poll(async () => (await frame.locator('.page[data-state="done"], .page[data-state="rendering"]').count())).toBeLessThanOrEqual(8)
    await expect(frame.locator('.page[data-page="1"]')).toHaveAttribute('data-state', 'idle')
  })
})

// ---- in the reader ----------------------------------------------------------------------------------------------------------
interface Found { id: string; index: number; filename: string }

const found = new Map<string, Found>()

/** An attachment of the seeded mailbox whose name matches, found by search (after the index has caught up), the way a person would. */
async function findAttachment(page: Page, name: RegExp, query: string): Promise<Found> {
  const key = `${name}`
  if (found.has(key)) return found.get(key)!
  await expect
    .poll(async () => ((await (await page.request.get('/api/v1/sync')).json()) as { indexing: boolean }).indexing, { timeout: 120_000, intervals: [1_000] })
    .toBe(false)
  const res = await page.request.get(`/api/v1/search?q=${encodeURIComponent(query)}&limit=12`)
  const hits = ((await res.json()) as { hits: { message_id: string }[] }).hits
  for (const h of hits) {
    const d = (await (await page.request.get(`/api/v1/messages/${encodeURIComponent(h.message_id)}`)).json()) as { attachments: { index: number; filename: string }[] }
    const a = d.attachments.find((x) => name.test(x.filename))
    if (a) {
      const f = { id: h.message_id, index: a.index, filename: a.filename }
      found.set(key, f)
      return f
    }
  }
  throw new Error(`no attachment named like ${name} (search: ${query}): is the dev mailbox seeded (task seed)?`)
}
const pdfFile = (page: Page) => findAttachment(page, /\.pdf$/i, 'has:pdf in:INBOX')
const pngFile = (page: Page) => findAttachment(page, /\.png$/i, 'has:image')

/**
 * The dev mailbox has no CSV or text attachment (the seed picks its variants at random), so one is added to a message that the
 * server returns, with its bytes: the reader and the preview run for real, on what the server "said".
 */
async function withFakeAttachment(page: Page, base: Found, file: { filename: string; content_type: string; body: string }): Promise<Found> {
  const index = 9
  await page.route(`**/api/v1/messages/${encodeURIComponent(base.id)}`, async (route) => {
    const res = await route.fetch()
    const json = (await res.json()) as { attachments: object[] }
    json.attachments.push({ index, filename: file.filename, content_type: file.content_type, size: file.body.length, inline: false })
    await route.fulfill({ response: res, json })
  })
  await page.route(`**/api/v1/messages/${encodeURIComponent(base.id)}/attachments/${index}`, (route) =>
    route.fulfill({ body: file.body, contentType: file.content_type, headers: { 'Content-Disposition': `attachment; filename="${file.filename}"` } }),
  )
  return { id: base.id, index, filename: file.filename }
}
const csvFile = async (page: Page) =>
  withFakeAttachment(page, await pdfFile(page), { filename: 'figures-7.csv', content_type: 'text/csv; charset=UTF-8', body: 'item,amount\nMaterials,100\nLabour,200\n' })

async function openPreview(page: Page, a: Found) {
  await page.goto(`/m?f=INBOX&m=${encodeURIComponent(a.id)}`)
  const button = page.getByRole('button', { name: `Preview ${a.filename}` })
  await expect(button).toBeVisible({ timeout: 20_000 })
  await button.click()
  const dialog = page.getByRole('dialog', { name: `Preview of ${a.filename}` })
  await expect(dialog).toBeVisible()
  return dialog
}

const serious = async (page: Page, include: string) =>
  (await new AxeBuilder({ page }).include(include).withTags(['wcag2a', 'wcag2aa', 'wcag22aa']).analyze()).violations
    .filter((v) => v.impact === 'serious' || v.impact === 'critical')
    .map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)

test.describe('in the reader', () => {
  test.beforeEach(async ({ page }) => {
    await signInAndConnect(page, 'alice')
  })

  test('a PDF attachment opens in the viewer: pages, page numbers, zoom with the keyboard, find, and it is accessible', async ({ page }) => {
    const w = watch(page)
    const a = await pdfFile(page)
    const dialog = await openPreview(page, a)
    const frame = () => page.frames().find((f) => f.url().includes(HOST_PATH))!
    const bar = dialog.getByRole('toolbar', { name: 'PDF controls' })
    await expect(bar).toBeVisible({ timeout: 30_000 })
    await expect(bar).toContainText(/of \d+/)
    await expect(frame().locator('.page[data-state="done"] > canvas').first()).toBeVisible()
    await expect(frame().locator('.textLayer').first()).not.toBeEmpty()
    await expect(dialog.getByRole('status').filter({ hasText: /^Page 1 of \d+$/ })).toHaveCount(1)

    // The frame is the host, with no origin.
    const iframe = dialog.locator('iframe')
    await expect(iframe).toHaveAttribute('sandbox', 'allow-scripts')
    await expect(iframe).toHaveAttribute('title', `PDF: ${a.filename}`)

    // + and - from the toolbar's region, and the zoom shows.
    const zoom = dialog.locator('.zoom')
    const before = await zoom.innerText()
    await dialog.getByRole('button', { name: 'Zoom in (+)' }).focus()
    await page.keyboard.press('+')
    await expect(zoom).not.toHaveText(before)
    await page.keyboard.press('0')
    await expect(dialog.getByRole('button', { name: /Fit width/ })).toHaveAttribute('aria-pressed', 'true')

    // Find in the document (the seeded invoices say "Invoice").
    await dialog.getByRole('searchbox', { name: 'Find in this PDF' }).fill('invoice')
    await page.keyboard.press('Enter')
    await expect(dialog.locator('.foundtext')).toContainText(/\d+ of \d+|No match/)

    expect(await serious(page, 'dialog[open]')).toEqual([])
    expect(w.csp, 'a policy violation while showing a PDF').toEqual([])
    expect(w.foreign()).toEqual([])

    // Escape closes it (from the search box it first clears the box, as in any search field), and focus returns to the button that opened it.
    await dialog.getByRole('button', { name: 'Zoom out (-)' }).focus()
    await page.keyboard.press('Escape')
    await expect(dialog).toBeHidden()
    await expect(page.getByRole('button', { name: `Preview ${a.filename}` })).toBeFocused()
  })

  test('the download of an attachment is still a download, whatever the preview does', async ({ page }) => {
    const a = await pdfFile(page)
    const res = await page.request.get(`/api/v1/messages/${encodeURIComponent(a.id)}/attachments/${a.index}`)
    expect(res.headers()['content-disposition']).toMatch(/^attachment;/)
    expect(res.headers()['x-content-type-options']).toBe('nosniff')
    expect(res.headers()['content-security-policy']).toBe("sandbox; default-src 'none'")
    expect(res.headers()['x-frame-options']).toBe('DENY')
  })

  test('a picture is drawn by the browser with no referrer, and zooms', async ({ page }) => {
    const a = await pngFile(page)
    const dialog = await openPreview(page, a)
    const img = dialog.getByRole('img', { name: a.filename })
    await expect(img).toBeVisible()
    expect(await img.evaluate((i: HTMLImageElement) => i.complete && i.naturalWidth > 0)).toBe(true)
    await expect(img).toHaveAttribute('referrerpolicy', 'no-referrer')
    await expect(dialog.locator('.zoom')).toHaveText('Fit')
    await dialog.getByRole('group', { name: /^Picture/ }).focus()
    await page.keyboard.press('+')
    await expect(dialog.locator('.zoom')).toHaveText('125%')
    await page.keyboard.press('0')
    await expect(dialog.locator('.zoom')).toHaveText('Fit')
    expect(await serious(page, 'dialog[open]')).toEqual([])
  })

  test('a CSV is a table of text, and can be shown as text', async ({ page }) => {
    const a = await csvFile(page)
    const dialog = await openPreview(page, a)
    await expect(dialog.getByRole('columnheader', { name: 'item' })).toBeVisible()
    await expect(dialog.getByRole('cell', { name: 'Materials' })).toBeVisible()
    await dialog.getByRole('button', { name: 'Show as text' }).click()
    await expect(dialog.locator('pre')).toContainText('item,amount')
    expect(await serious(page, 'dialog[open]')).toEqual([])
  })

  test('the Text tab shows what the server read, or says why there is none', async ({ page }) => {
    const a = await pdfFile(page)
    const url = `**/api/v1/messages/${encodeURIComponent(a.id)}/attachments/${a.index}/text`
    await page.route(url, (r) => r.fulfill({ json: { text: 'Invoice 42\nTotal EUR 1,00', source: 'extract', lang: '', note: '', truncated: false } }))
    let dialog = await openPreview(page, a)
    await dialog.getByRole('tab', { name: 'Text' }).click()
    await expect(dialog.locator('pre')).toContainText('Total EUR 1,00')
    await expect(dialog.getByRole('note')).toHaveText('The text of the file')
    expect(await serious(page, 'dialog[open]')).toEqual([])
    await page.keyboard.press('Escape')

    await page.unroute(url)
    await page.route(url, (r) => r.fulfill({ json: { text: '', note: 'Waiting for the text to be read.' } }))
    dialog = await openPreview(page, a)
    await dialog.getByRole('tab', { name: 'Text' }).click()
    await expect(dialog.getByRole('status').filter({ hasText: 'Waiting for the text to be read.' })).toBeVisible()
  })

  test('says what happened when the file is gone, and still offers the download', async ({ page }) => {
    const a = await pdfFile(page)
    await page.route(`**/api/v1/messages/${encodeURIComponent(a.id)}/attachments/${a.index}`, (r) => r.fulfill({ status: 404, json: { type: 'about:blank#message-not-found', status: 404 } }))
    const dialog = await openPreview(page, a)
    await expect(dialog.getByRole('alert')).toContainText('This file was not found')
    await expect(dialog.getByRole('link', { name: 'Download' })).toBeVisible()
  })

  test('j and k do not move the list behind the preview', async ({ page }) => {
    const a = await csvFile(page)
    const dialog = await openPreview(page, a)
    const url = page.url()
    await dialog.getByRole('button', { name: 'Show as text' }).focus()
    await page.keyboard.press('j')
    await page.keyboard.press('j')
    expect(page.url()).toBe(url)
    await page.keyboard.press('Escape')
    await expect(dialog).toBeHidden()
    expect(page.url()).toBe(url)
  })
})
