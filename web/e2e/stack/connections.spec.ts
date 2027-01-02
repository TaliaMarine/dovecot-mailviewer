import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { csrf, ORIGIN, signInAndConnect, signOutEverywhere } from './helpers'

// Real browser, real SPA, real backend: Settings → Connections (docs/spec/10 §3, 20 P4) on alice's account. It needs the server started
// with FRK_MCP_ENABLED=true, which deploy/dev/env.sh does.

test.afterEach(async ({ page }) => {
  await cleanUp(page)
  await signOutEverywhere(page)
})

/** A token cannot be deleted, only revoked: the ones this spec made are revoked. */
async function cleanUp(page: Page) {
  const headers = { Origin: ORIGIN, 'X-CSRF-Token': await csrf(page) }
  const res = await page.request.get('/api/v1/tokens')
  if (!res.ok()) return
  const list = (await res.json()) as { tokens: { id: number; name: string; revoked_at?: string }[] }
  for (const t of list.tokens) if (t.name.startsWith('e2e ') && !t.revoked_at) await page.request.delete(`/api/v1/tokens/${t.id}`, { headers })
}

const serious = (violations: { id: string; impact?: string | null; nodes: { target: unknown[] }[] }[]) =>
  violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).slice(0, 2).join(' | ')}`)

async function openConnections(page: Page) {
  await page.getByRole('button', { name: /^Account menu for / }).click()
  await page.getByRole('button', { name: 'Connections' }).click()
  const dlg = page.getByRole('dialog', { name: 'Connections' })
  await expect(dlg).toBeVisible()
  return dlg
}

/** The secret in the window that shows it once. */
async function readSecret(page: Page, heading: RegExp) {
  const secretDialog = page.getByRole('dialog', { name: heading })
  await expect(secretDialog).toBeVisible()
  await expect(secretDialog.getByText('This is the only time the secret is shown.')).toBeVisible()
  const secret = (await secretDialog.locator('pre').first().innerText()).trim()
  expect(secret).toMatch(/^frk_pat_[a-z2-7]+$/)
  return { secretDialog, secret }
}

test.describe('connections', () => {
  test.beforeEach(async ({ context, page }) => {
    await context.grantPermissions(['clipboard-read', 'clipboard-write'])
    await signInAndConnect(page, 'alice')
  })

  test('a token is made with a limit, its secret is shown once, and it is rotated, read and revoked', async ({ page }) => {
    const name = `e2e token ${Date.now()}`
    let dlg = await openConnections(page)
    await expect(dlg.getByRole('heading', { name: 'Access tokens' })).toBeVisible()

    // The form: nothing that changes the archive is ticked, and the limits are folded away until asked for.
    await dlg.getByRole('button', { name: 'Make a token…' }).click()
    await expect(dlg.getByRole('heading', { name: 'Make a token' })).toBeFocused()
    await expect(dlg.getByRole('checkbox', { name: /Search/ })).toBeChecked()
    await expect(dlg.getByRole('checkbox', { name: /Organize/ })).not.toBeChecked()
    await expect(dlg.getByText('it never changes your mail server')).toBeVisible()
    await expect(dlg.getByLabel('Nothing older than')).toBeHidden()
    await dlg.getByLabel('Name', { exact: true }).fill(name)
    await dlg.getByText('Limit what this token can see').click()
    await dlg.getByRole('checkbox', { name: 'newsletters' }).check()
    await dlg.getByLabel('Nothing older than').fill('2020-01-01')
    await dlg.getByRole('button', { name: 'Make the token' }).click()

    // The secret is shown once, and copies.
    const first = await readSecret(page, /^Secret for /)
    await expect(first.secretDialog.locator('pre').nth(1)).toContainText(`"Authorization": "Bearer ${first.secret}"`)
    await expect(first.secretDialog.locator('pre').nth(2)).toContainText(`claude mcp add --transport http franking `)
    await first.secretDialog.getByRole('button', { name: 'Copy the secret' }).click()
    await expect(first.secretDialog.getByRole('status')).toHaveText('Copied')
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(first.secret)
    await first.secretDialog.getByRole('button', { name: 'Done' }).click()
    await expect(first.secretDialog).toBeHidden()
    await expect(page.getByText(first.secret)).toHaveCount(0) // dropped from the page when the window closed

    // The list has it, with its limits in words and never the secret.
    const item = dlg.getByRole('listitem').filter({ hasText: name })
    await expect(item).toContainText('frk_pat_' + first.secret.slice(8, 12) + '…')
    await expect(item).toContainText('Nothing in the bundle “newsletters”')
    await expect(item).toContainText('Nothing from before 2020-01-01')
    await expect(item).toContainText('expires in 30 days')
    await expect(item).toContainText('Never used.')
    expect(await page.content()).not.toContain(first.secret)

    // Reloading never shows it again, and neither does the API.
    await page.reload()
    dlg = await openConnections(page)
    await expect(dlg.getByRole('listitem').filter({ hasText: name })).toBeVisible()
    expect(await page.content()).not.toContain(first.secret)
    expect(await (await page.request.get('/api/v1/tokens')).text()).not.toContain(first.secret)

    // Rotating gives a different secret.
    await dlg.getByRole('button', { name: `Rotate ${name}` }).click()
    const second = await readSecret(page, /^New secret for /)
    expect(second.secret).not.toBe(first.secret)
    await second.secretDialog.getByRole('button', { name: 'Close' }).click() // nothing copied: the first try only warns
    await expect(second.secretDialog.getByRole('status')).toContainText('You have not copied the secret')
    await second.secretDialog.getByRole('button', { name: 'Close' }).click()
    await expect(second.secretDialog).toBeHidden()
    await expect(page.getByText(second.secret)).toHaveCount(0)

    // Nothing has called yet.
    await dlg.getByRole('button', { name: `Activity of ${name}` }).click()
    await expect(dlg.getByRole('heading', { name: `Activity of “${name}”` })).toBeFocused()
    await expect(dlg.getByText('This token has not made a call yet.')).toBeVisible()
    await dlg.getByRole('button', { name: 'Back to the tokens' }).click()

    // Revoking asks first, then greys the token out.
    await dlg.getByRole('button', { name: `Revoke ${name}` }).click()
    await expect(dlg.getByText('It takes effect at the next call the token makes.')).toBeVisible()
    await dlg.getByRole('button', { name: `Revoke “${name}”` }).click()
    await expect(dlg.getByRole('status').first()).toContainText('stops working at its next call')
    const revoked = dlg.getByRole('listitem').filter({ hasText: name })
    await expect(revoked).toHaveClass(/revoked/)
    await expect(revoked).toContainText('revoked')
    await expect(revoked.getByRole('button', { name: `Rotate ${name}` })).toHaveCount(0)
  })

  test('a token can be renamed and can lose scopes and limits, and the limits are shown as a search', async ({ page }) => {
    const name = `e2e edit ${Date.now()}`
    const dlg = await openConnections(page)
    await dlg.getByRole('button', { name: 'Make a token…' }).click()
    await dlg.getByLabel('Name', { exact: true }).fill(name)
    await dlg.getByRole('checkbox', { name: /Read messages/ }).check()
    await dlg.getByText('Limit what this token can see').click()
    await dlg.getByRole('checkbox', { name: 'security' }).check()
    await dlg.getByRole('button', { name: 'Make the token' }).click()
    const made = await readSecret(page, /^Secret for /)
    await made.secretDialog.getByRole('button', { name: 'Copy the secret' }).click()
    await made.secretDialog.getByRole('button', { name: 'Done' }).click()

    await dlg.getByRole('button', { name: `Edit ${name}` }).click()
    await expect(dlg.getByText('Scopes can only be taken away.')).toBeVisible()
    await expect(dlg.getByRole('checkbox', { name: /Export/ })).toHaveCount(0)
    await expect(dlg.locator('code.query')).toHaveText('-bundle:"security"')
    await dlg.getByLabel('Name', { exact: true }).fill(`${name} renamed`)
    await dlg.getByRole('checkbox', { name: /Read messages/ }).uncheck()
    await dlg.getByRole('checkbox', { name: 'security' }).uncheck()
    await dlg.getByRole('button', { name: 'Save the changes' }).click()
    const item = dlg.getByRole('listitem').filter({ hasText: `${name} renamed` })
    await expect(item).toContainText('Not limited')
    await expect(item.getByRole('list', { name: 'Scopes' }).getByRole('listitem')).toHaveText(['Search'])
  })

  test('the list and the form have no serious accessibility problems', async ({ page }) => {
    const name = `e2e axe ${Date.now()}`
    const dlg = await openConnections(page)
    await dlg.getByRole('button', { name: 'Make a token…' }).click()
    await dlg.getByLabel('Name', { exact: true }).fill(name)
    await dlg.getByText('Limit what this token can see').click()
    await expect(dlg.getByLabel('Nothing older than')).toBeVisible()
    let { violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag22aa']).analyze()
    expect(serious(violations)).toEqual([])

    await dlg.getByRole('button', { name: 'Make the token' }).click()
    const made = await readSecret(page, /^Secret for /)
    ;({ violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag22aa']).analyze())
    expect(serious(violations)).toEqual([])
    await made.secretDialog.getByRole('button', { name: 'Copy the secret' }).click()
    await made.secretDialog.getByRole('button', { name: 'Done' }).click()

    await expect(dlg.getByRole('listitem').filter({ hasText: name })).toBeVisible()
    ;({ violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag22aa']).analyze())
    expect(serious(violations)).toEqual([])

    await dlg.getByRole('button', { name: `Activity of ${name}` }).click()
    await expect(dlg.getByText('This token has not made a call yet.')).toBeVisible()
    ;({ violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag22aa']).analyze())
    expect(serious(violations)).toEqual([])
  })
})

// The endpoint itself, with a token made through the API, against alice's real mailbox (Dovecot over IMAP) and the real index:
// a client that is not a browser reads, searches and files mail, and is refused what its token does not allow.
test.describe('the endpoint', () => {
  const MCP = (process.env.FRK_E2E_ORIGIN ?? 'http://localhost:8080') + '/mcp'

  test.beforeEach(async ({ page }) => {
    await signInAndConnect(page, 'alice')
    await expect
      .poll(async () => ((await (await page.request.get('/api/v1/sync')).json()) as { indexing: boolean }).indexing, { timeout: 120_000, intervals: [1_000] })
      .toBe(false)
  })

  async function rpc(secret: string, method: string, params: object = {}) {
    const res = await fetch(MCP, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Accept: 'application/json, text/event-stream', Authorization: `Bearer ${secret}`, 'Mcp-Method': method },
      body: JSON.stringify({ jsonrpc: '2.0', id: 1, method, params }),
    })
    const text = await res.text()
    let json: { result?: any } | null = null // eslint-disable-line @typescript-eslint/no-explicit-any
    try {
      json = JSON.parse(text.startsWith('event:') ? text.split('data: ')[1]! : text)
    } catch {
      // a refusal is plain text
    }
    return { status: res.status, json }
  }
  type ToolResult = { isError?: boolean; structuredContent?: any; content: { text: string }[] } // eslint-disable-line @typescript-eslint/no-explicit-any
  const tool = async (secret: string, name: string, args: object) => {
    const r = await rpc(secret, 'tools/call', { name, arguments: args })
    return r.json!.result as ToolResult
  }

  test('a token searches and reads, and only files mail when its scope says so', async ({ page }) => {
    const headers = { Origin: ORIGIN, 'X-CSRF-Token': await csrf(page) }
    const make = async (name: string, scopes: string[]) => {
      const res = await page.request.post('/api/v1/tokens', { headers, data: { name, scopes, expires_in_days: 1 } })
      expect(res.ok()).toBeTruthy()
      return ((await res.json()) as { secret: string }).secret
    }
    const reader = await make(`e2e reader ${Date.now()}`, ['mail:search', 'mail:read'])
    const organizer = await make(`e2e organizer ${Date.now()}`, ['mail:search', 'organize:write'])

    expect((await rpc('frk_pat_' + 'a'.repeat(58), 'tools/list')).status).toBe(401)
    const list = await rpc(reader, 'tools/list')
    expect(list.json!.result.tools.map((t: { name: string }) => t.name)).toEqual(expect.arrayContaining(['search_messages', 'get_message', 'tag_messages']))

    const found = await tool(reader, 'search_messages', { query: 'subject:"Hostile HTML"', limit: 5 })
    expect(found.isError).toBeFalsy()
    expect(found.structuredContent.items.length).toBeGreaterThan(0)
    expect(found.structuredContent.notice).toContain('untrusted')
    const id = found.structuredContent.items[0].id as string

    // The message is read live from the mail server, as text, between the untrusted-data markers.
    const msg = await tool(reader, 'get_message', { id })
    expect(msg.isError).toBeFalsy()
    expect(msg.structuredContent.body).toMatch(/^<<<UNTRUSTED EMAIL TEXT/)

    // A token without organize:write cannot file, although the tool is listed.
    const refused = await tool(reader, 'tag_messages', { ids: [id], add: ['e2e mcp'], create_missing: true })
    expect(refused.isError).toBe(true)
    expect(refused.content[0]!.text).toContain('insufficient_scope')

    // One with it can, and takes the whole batch back.
    const name = `e2e/mcp ${Date.now()}`
    const done = await tool(organizer, 'tag_messages', { ids: [id], add: [name], create_missing: true, rationale: 'an end-to-end test' })
    expect(done.isError).toBeFalsy()
    const change = done.structuredContent.changes[0]
    expect(change.changed).toBe(1)
    const seen = await tool(organizer, 'search_messages', { query: `tag:"${name}"` })
    expect(seen.structuredContent.items).toHaveLength(1)
    const undone = await tool(organizer, 'undo_batch', { batch_id: change.batch_id })
    expect(undone.isError).toBeFalsy()
    expect((await tool(organizer, 'search_messages', { query: `tag:"${name}"` })).structuredContent.items).toHaveLength(0)

    // The person sees what the token did.
    const tokens = (await (await page.request.get('/api/v1/tokens')).json()) as { tokens: { id: number; name: string }[] }
    const mine = tokens.tokens.find((t) => t.name.startsWith('e2e organizer'))!
    const act = (await (await page.request.get(`/api/v1/tokens/${mine.id}/activity`)).json()) as { calls: { tool: string; ok: boolean }[] }
    expect(act.calls.map((c) => c.tool)).toEqual(expect.arrayContaining(['tag_messages', 'undo_batch']))

    // Revoking stops the next call.
    await page.request.delete(`/api/v1/tokens/${mine.id}`, { headers })
    expect((await rpc(organizer, 'tools/list')).status).toBe(401)
    const tags = (await (await page.request.get('/api/v1/tags')).json()) as { tags: { id: number; name: string }[] }
    for (const t of tags.tags) if (t.name.startsWith('e2e/mcp')) await page.request.delete(`/api/v1/tags/${t.id}`, { headers })
  })
})
