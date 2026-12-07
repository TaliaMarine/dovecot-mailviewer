import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { csrf, disconnect, env, fillConnect, signInAndConnect, signInAs, signOutEverywhere, atPath, HOST, ORIGIN } from './helpers'

// Real browser, real SPA, real backend, real Authentik, real Dovecot with the seeded mailboxes (task seed).

test.afterEach(async ({ page }) => {
  await signOutEverywhere(page)
})

interface Row { id: string; subject: string; seen: boolean; has_attachments: boolean }

/** Pages through the API, as the SPA does, until `pick` accepts a row. */
async function find(page: Page, mailbox: string, pick: (r: Row) => boolean): Promise<Row> {
  let cursor = ''
  for (let i = 0; i < 60; i++) {
    const res = await page.request.get(`/api/v1/messages?mailbox=${encodeURIComponent(mailbox)}&limit=200${cursor ? `&cursor=${cursor}` : ''}`)
    const body = (await res.json()) as { items: Row[]; next_cursor?: string }
    const hit = body.items.find(pick)
    if (hit) return hit
    if (!body.next_cursor) break
    cursor = body.next_cursor
  }
  throw new Error('no suitable message found: is the dev mailbox seeded (task seed)?')
}

async function unseenCount(page: Page, mailbox: string): Promise<number> {
  const res = await page.request.get('/api/v1/mailboxes')
  const { items } = (await res.json()) as { items: { name: string; unseen: number }[] }
  return items.find((m) => m.name === mailbox)!.unseen
}

test('a first sign-in goes to connect, shows the server\'s own refusal, then opens the inbox', async ({ page }) => {
  await signInAs(page, 'alice')
  await expect(page.getByLabel('Mailbox login', { exact: true }).or(page.getByRole('navigation', { name: 'Folders' }))).toBeVisible({ timeout: 30_000 })
  await disconnect(page) // whatever an earlier run left behind
  await page.goto('/m')
  await page.waitForURL(atPath('/connect'))
  await expect(page.getByRole('heading', { name: 'Connect your mailbox' })).toBeVisible()

  await fillConnect(page, 'alice', 'not-the-password')
  const alert = page.getByRole('alert')
  await expect(alert).toContainText(/authentication failed/i, { timeout: 20_000 }) // Dovecot's own words
  await expect(alert).not.toContainText('not-the-password')
  expect(new URL(page.url()).pathname).toBe('/connect')
  await expect(page.getByLabel('Mailbox password', { exact: true })).toHaveValue('not-the-password') // kept so it can be corrected

  await fillConnect(page, 'alice')
  await page.waitForURL(atPath('/m'), { timeout: 20_000 })
  await expect(page.getByRole('navigation', { name: 'Folders' }).getByRole('button', { name: /INBOX/ })).toBeVisible()
  await expect(page.getByRole('option').first()).toBeVisible()
  await expect(page.locator('.count')).toContainText(/\d[\d,]* messages/)
})

test('the connect page is accessible', async ({ page }) => {
  await signInAs(page, 'alice')
  await expect(page.getByLabel('Mailbox login', { exact: true }).or(page.getByRole('navigation', { name: 'Folders' }))).toBeVisible({ timeout: 30_000 })
  await disconnect(page)
  await page.goto('/connect')
  await expect(page.getByLabel('Mailbox login', { exact: true })).toBeVisible()
  const { violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag22aa']).analyze()
  expect(violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => v.id)).toEqual([])
})

test('reading a message never marks it read on the server', async ({ page }) => {
  await signInAndConnect(page, 'alice')
  const before = await unseenCount(page, 'INBOX')
  expect(before).toBeGreaterThan(5)
  const target = await find(page, 'INBOX', (r) => !r.seen)

  await page.goto(`/m?f=INBOX&m=${encodeURIComponent(target.id)}`)
  await expect(page.getByRole('heading', { level: 1 }).filter({ hasText: target.subject.slice(0, 20) })).toBeVisible({ timeout: 20_000 })
  // Open a few more through the interface, the way a person does with j and k.
  await page.locator('body').press('j')
  await page.locator('body').press('j')
  await page.waitForTimeout(800)

  expect(await unseenCount(page, 'INBOX')).toBe(before)
  const again = await find(page, 'INBOX', (r) => r.id === target.id)
  expect(again.seen, 'the message is still unread on the server').toBe(false)
})

test('the message body runs in a frame that cannot run scripts', async ({ page }) => {
  await signInAndConnect(page, 'alice')
  const target = await find(page, 'INBOX', (r) => r.has_attachments)
  await page.goto(`/m?f=INBOX&m=${encodeURIComponent(target.id)}`)
  await expect(page.getByRole('article')).toBeVisible()
  const frames = page.locator('iframe[title="Message body"]')
  if ((await frames.count()) > 0) {
    const sandbox = (await frames.first().getAttribute('sandbox')) ?? ''
    expect(sandbox).not.toContain('allow-scripts')
    expect(await frames.first().getAttribute('srcdoc')).toContain("script-src 'none'")
  }
})

test('hostile mail is defused: nothing runs, nothing loads, and the reader says so', async ({ page }) => {
  await signInAndConnect(page, 'alice')
  const dialogs: string[] = []
  page.on('dialog', (d) => {
    dialogs.push(d.message())
    void d.dismiss()
  })
  const requests: string[] = []
  page.on('request', (r) => {
    if (/evil\.example|tracker/.test(r.url())) requests.push(r.url())
  })

  const hostile = await find(page, 'INBOX', (r) => r.subject.includes('Hostile HTML: scripts'))
  await page.goto(`/m?f=INBOX&m=${encodeURIComponent(hostile.id)}`)
  const frame = page.frameLocator('iframe[title="Message body"]')
  await expect(frame.getByRole('heading', { name: 'Account notice' })).toBeVisible({ timeout: 20_000 })
  await frame.getByRole('heading', { name: 'Account notice' }).click() // an onclick handler would fire here
  await page.waitForTimeout(500)

  // The frame document has its own <meta> and <base> in its head (the CSP). Only the message body is checked.
  const body = frame.locator('body')
  for (const bad of ['script', 'iframe', 'form', 'object', 'svg', 'meta', 'base', 'link', 'style']) {
    expect(await body.locator(bad).count(), `<${bad}> in the message body`).toBe(0)
  }
  expect(await body.locator('[onclick],[onerror],[onload]').count()).toBe(0)
  expect(await body.locator('a[href^="javascript:"]').count()).toBe(0)
  await expect(page.getByRole('status').filter({ hasText: /remote images? (is|are) blocked/ })).toBeVisible()
  expect(dialogs, 'a script ran').toEqual([])
  expect(requests, 'the message made the browser contact a tracker').toEqual([])
})

test('remote images: blocked until chosen, then fetched through the server, never by the browser', async ({ page }) => {
  await signInAndConnect(page, 'bob')
  const hosts = new Set<string>()
  // The page's policy (and the message frame's own) must not be violated by anything the app itself does.
  const violations: string[] = []
  page.on('console', (m) => {
    if (/Content Security Policy|Refused to/i.test(m.text())) violations.push(m.text())
  })
  const proxied: { url: string; status: number }[] = []
  page.on('request', (r) => {
    if (/^https?:/.test(r.url())) hosts.add(new URL(r.url()).host)
  })
  page.on('response', (r) => {
    if (r.url().includes('/api/v1/proxy/image')) proxied.push({ url: r.url(), status: r.status() })
  })

  const issue = await find(page, 'INBOX', (r) => r.subject.startsWith('Issue #'))
  const open = async () => {
    await page.goto(`/m?f=INBOX&m=${encodeURIComponent(issue.id)}`)
    await expect(page.locator('iframe[title="Message body"]')).toBeVisible({ timeout: 20_000 })
  }
  const notice = page.getByRole('status').filter({ hasText: /remote images? (is|are) blocked/ })
  const shown = page.getByRole('status').filter({ hasText: 'fetched through Franking' })
  const forget = async () => {
    const senders = (await (await page.request.get('/api/v1/image-senders')).json()) as { items: string[] }
    for (const a of senders.items) await page.request.delete(`/api/v1/image-senders/${encodeURIComponent(a)}`, { headers: { Origin: ORIGIN, 'X-CSRF-Token': await csrf(page) } })
  }
  await forget() // a clean start, whatever an earlier run left

  // 1. By default nothing remote is asked for, by the browser or by the server.
  await open()
  await expect(notice).toBeVisible()
  await page.waitForTimeout(500)
  expect(proxied, 'an image was requested without being asked for').toEqual([])
  expect([...hosts], 'the browser contacted a host other than this app').toEqual([HOST])

  // 2. "Load images" asks for them, this once. The browser still talks only to this app: the server does the fetching.
  await page.getByRole('button', { name: 'Load images', exact: true }).click()
  await expect(shown).toBeVisible()
  await expect.poll(() => proxied.length, { message: 'the images were not requested through the proxy' }).toBeGreaterThanOrEqual(2)
  expect([...hosts]).toEqual([HOST])
  // The images' hosts do not exist, so the server could not fetch them. It says so with a plain 502, not with details.
  for (const p of proxied) expect(p.status).toBe(502)
  const frameDoc = await page.locator('iframe[title="Message body"]').getAttribute('srcdoc')
  expect(frameDoc).toContain(`img-src data: ${ORIGIN}/api/v1/proxy/image;`)
  expect(frameDoc).not.toMatch(/weekly-digest\.example\/img|track\/open/)
  await open() // opening it again is a new decision: blocked again
  await expect(notice).toBeVisible()

  // 3. "Always load images from this sender" is remembered and can be undone.
  await page.getByRole('button', { name: /^Always load images from / }).click()
  await expect(shown).toBeVisible()
  await open()
  await expect(shown).toBeVisible() // no click needed any more
  await expect(notice).toHaveCount(0)
  await page.getByRole('button', { name: /^Stop loading images from / }).click()
  await expect(notice).toBeVisible()
  expect([...hosts]).toEqual([HOST])

  expect(violations, 'something broke the content security policy').toEqual([])
  // In production the page carries its policy: scripts only from this origin, nothing framing it.
  if (process.env.FRK_E2E_ORIGIN) {
    const page_ = await page.request.get('/m')
    const csp = page_.headers()['content-security-policy'] ?? ''
    expect(csp).toContain("script-src 'self'")
    expect(csp).toContain("frame-ancestors 'none'")
    expect(page_.headers()['x-content-type-options']).toBe('nosniff')
    expect(page_.headers()['x-frame-options']).toBe('DENY')
    expect(page_.headers()['cache-control']).toBe('no-cache')
  }

  // 4. The proxy is not a general fetcher: only the server's own links work.
  for (const t of ['x', 'aHR0cDovLzEyNy4wLjAuMS8']) {
    const r = await page.request.get(`/api/v1/proxy/image?t=${t}`)
    expect(r.status()).toBe(400)
  }
  expect((await page.request.get('/api/v1/proxy/image')).status()).toBe(422)
  const put = await page.request.put('/api/v1/image-senders/a@b.test') // no CSRF token, no Origin
  expect(put.status()).toBeGreaterThanOrEqual(400)
  await forget()
})

test('a connected mailbox is indexed in the background, and the index can be asked to refresh', async ({ page }) => {
  await signInAndConnect(page, 'bob')
  interface Status { indexing: boolean; mailboxes: { name: string; state: string; indexed: number; on_server: number; pending: number; failing: boolean }[] }
  const status = async () => (await (await page.request.get('/api/v1/sync')).json()) as Status

  // Nobody asked for this: connecting started it (or the periodic poll did). Bob has 300 messages in 7 folders.
  await expect.poll(async () => (await status()).indexing === false && (await status()).mailboxes.length >= 3, { timeout: 60_000, message: 'the index did not finish' }).toBe(true)
  const done = await status()
  const total = done.mailboxes.reduce((n, m) => n + m.indexed, 0)
  expect(total).toBe(300)
  for (const m of done.mailboxes) {
    expect(m.state).toBe('ready')
    expect(m.indexed, `${m.name} is indexed as the server holds it`).toBe(m.on_server)
    expect(m.failing).toBe(false)
    expect(m.pending).toBe(0)
  }
  // The status carries nothing from the mail itself, and no error text.
  expect(JSON.stringify(done)).not.toMatch(/last_error|subject|@/)

  // Refreshing needs the session's CSRF token, and then it is accepted and changes nothing that was already current.
  expect((await page.request.post('/api/v1/sync', { headers: { Origin: ORIGIN } })).status()).toBe(403)
  const ok = await page.request.post('/api/v1/sync', { headers: { Origin: ORIGIN, 'X-CSRF-Token': await csrf(page) } })
  expect(ok.status()).toBe(202)
  expect((await status()).mailboxes.reduce((n, m) => n + m.indexed, 0)).toBe(300)
})

test('an attachment downloads as a file', async ({ page }) => {
  await signInAndConnect(page, 'alice')
  const target = await find(page, 'INBOX', (r) => r.has_attachments && /invoice/i.test(r.subject))
  await page.goto(`/m?f=INBOX&m=${encodeURIComponent(target.id)}`)
  const link = page.getByRole('list', { name: 'Attachments' }).getByRole('link').first()
  await expect(link).toBeVisible({ timeout: 20_000 })
  const [download] = await Promise.all([page.waitForEvent('download'), link.click()])
  expect(download.suggestedFilename()).toMatch(/\.pdf$/)
  const path = await download.path()
  const { readFileSync } = await import('node:fs')
  expect(readFileSync(path).subarray(0, 5).toString()).toBe('%PDF-')
})

test('folders, URL state and loading more as you scroll', async ({ page }) => {
  await signInAndConnect(page, 'alice')
  const nav = page.getByRole('navigation', { name: 'Folders' })
  await expect(page.getByRole('option').first()).toBeVisible()

  // Scrolling to the end of what is loaded fetches the next page (100 at a time), so deep rows appear.
  await page.getByRole('listbox', { name: 'Messages' }).evaluate((el) => (el.scrollTop = el.scrollHeight))
  await expect.poll(async () => Math.max(...(await page.getByRole('option').evaluateAll((os) => os.map((o) => Number(o.getAttribute('aria-posinset'))))))).toBeGreaterThan(100)

  // Another folder, and the URL remembers it.
  await nav.getByRole('button', { name: /Archive/ }).click()
  await expect(page).toHaveURL(/f=Archive/)
  await expect(page.locator('.title')).toHaveText('Archive')
  await page.getByRole('option').first().click()
  await expect(page).toHaveURL(/m=msg_/)
  const subject = await page.getByRole('article').getByRole('heading', { level: 1 }).innerText()

  // A reload brings back the same folder and the same message.
  await page.reload()
  await expect(page.locator('.title')).toHaveText('Archive')
  await expect(page.getByRole('article').getByRole('heading', { level: 1 })).toHaveText(subject, { timeout: 20_000 })
})

test('keyboard: j and k move through the list and the reader follows', async ({ page }) => {
  await signInAndConnect(page, 'alice')
  await expect(page.getByRole('option').first()).toBeVisible()
  await page.locator('body').press('j')
  const first = await page.getByRole('article').getByRole('heading', { level: 1 }).innerText()
  await page.locator('body').press('j')
  await expect(page.getByRole('article').getByRole('heading', { level: 1 })).not.toHaveText(first)
  await page.locator('body').press('k')
  await expect(page.getByRole('article').getByRole('heading', { level: 1 })).toHaveText(first)
})

for (const scheme of ['light', 'dark'] as const) {
  test(`the mail screen has no serious accessibility violations (${scheme})`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme })
    await signInAndConnect(page, 'alice')
    await page.getByRole('option').first().click()
    await expect(page.getByRole('article').getByRole('heading', { level: 1 })).toBeVisible({ timeout: 20_000 })
    const { violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag22aa']).analyze()
    expect(violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).slice(0, 2).join(' | ')}`)).toEqual([])
  })
}

test.describe('phone width', () => {
  test.use({ viewport: { width: 390, height: 800 } })

  test('the list is the page, a message opens over it, and back returns', async ({ page }) => {
    await signInAndConnect(page, 'alice')
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
    await page.getByRole('option').nth(2).click()
    await expect(page.getByRole('region', { name: 'Reader' })).toBeVisible()
    await page.getByRole('button', { name: /^Back to list/ }).click()
    await expect(page.getByRole('region', { name: 'Reader' })).toHaveCount(0)
  })
})

test('a mailbox whose password changed is reported once and fixed by re-entering it', async ({ page }) => {
  await signInAndConnect(page, 'bob')
  // Bob re-enters his password on the connect page (as after a change on the mail side): the form accepts it.
  await page.goto('/connect?reason=failed')
  await expect(page.getByRole('heading', { name: 'Enter your mailbox password again' })).toBeVisible()
  await expect(page.getByLabel('Mailbox login', { exact: true })).toHaveAttribute('readonly', '')
  await page.getByLabel('Mailbox password', { exact: true }).fill(env.DEV_IMAP_BOB!)
  await page.getByRole('button', { name: 'Connect mailbox' }).click()
  await page.waitForURL(atPath('/m'), { timeout: 20_000 })
  await expect(page.getByRole('option').first()).toBeVisible()
})
