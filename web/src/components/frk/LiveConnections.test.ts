import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import LiveConnections from './LiveConnections.vue'

beforeAll(() => {
  // jsdom has no modal dialogs.
  HTMLDialogElement.prototype.showModal = function () {
    this.setAttribute('open', '')
  }
  HTMLDialogElement.prototype.close = function () {
    this.removeAttribute('open')
    this.dispatchEvent(new Event('close'))
  }
})
afterEach(() => vi.unstubAllGlobals())

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const options = {
  enabled: true,
  max_lifetime_days: 365,
  allow_no_expiry: false,
  url: 'https://mail.test/mcp',
  scopes: [
    { name: 'mail:search', description: 'Search.', default: true },
    { name: 'organize:write', description: 'Tags.', default: false },
  ],
}
const soon = new Date(Date.now() + 23.2 * 86_400_000).toISOString()
const token = (extra: object = {}) => ({ id: 1, name: 'Laptop', prefix: 'frk_pat_ab12', scopes: ['mail:search'], restrictions: {}, created_at: '2027-01-01T00:00:00Z', expires_at: soon, ...extra })

function stub(state: { tokens: object[] }, extra?: (method: string, path: string, body: unknown) => Response | undefined) {
  const calls: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (req: Request) => {
    const url = new URL(req.url)
    const path = url.pathname.replace('/api/v1', '')
    const body = ['POST', 'PATCH'].includes(req.method) ? await req.json().catch(() => undefined) : undefined
    calls.push(`${req.method} ${path}`)
    const custom = extra?.(req.method, path, body)
    if (custom) return custom
    if (req.method === 'GET' && path === '/tokens') return json({ tokens: state.tokens, options })
    return json({ detail: 'no route' }, 404)
  }))
  return calls
}

async function open(state: { tokens: object[] }, extra?: Parameters<typeof stub>[1]) {
  const calls = stub(state, extra)
  const w = mount(LiveConnections, {
    props: { lenses: [{ name: 'Work' }], folders: [{ name: 'INBOX', selectable: true }], cases: [{ name: 'Landlord' }] },
    attachTo: document.body,
  })
  ;(w.vm as unknown as { show: () => void }).show()
  await flushPromises()
  return { w, calls }
}
const button = (w: ReturnType<typeof mount>, name: string) => w.findAll('button').find((b) => (b.attributes('aria-label') ?? b.text()) === name || b.text() === name)!

describe('Connections', () => {
  it('explains what a token is for when there is none', async () => {
    const { w } = await open({ tokens: [] })
    expect(w.find('dialog').attributes('aria-labelledby')).toBeTruthy()
    expect(w.text()).toContain('No tokens yet.')
    expect(w.text()).toContain('An access token lets an AI assistant')
    expect(w.text()).not.toContain('Revoke all')
    w.unmount()
  })

  it('points to the help page on using a token with an AI', async () => {
    const { w } = await open({ tokens: [] })
    await button(w, 'How do I use a token with an AI?').trigger('click')
    expect(w.emitted('help')).toEqual([['ai-agents']])
    w.unmount()
  })

  it('lists a token with its scopes, its limits in words, when it was used, and how long it lasts', async () => {
    const lastUsed = new Date(Date.now() - 5 * 60_000).toISOString()
    const { w } = await open({
      tokens: [token({ scopes: ['mail:search', 'organize:write'], restrictions: { exclude_bundles: ['security'] }, last_used_at: lastUsed, last_used_ip: '10.0.0.7', last_client: 'claude-code 2.1' })],
    })
    const li = w.find('ul.list > li')
    expect(li.text()).toContain('Laptop')
    expect(li.text()).toContain('frk_pat_ab12…')
    expect(li.findAll('ul.chips li').map((c) => c.text())).toEqual(['Search', 'Organize'])
    expect(li.text()).toContain('Nothing in the bundle “security”')
    expect(li.text()).toContain('Last used 5 minutes ago from 10.0.0.7 by claude-code 2.1')
    expect(li.text()).toContain('expires in 23 days')
    w.unmount()
  })

  it('shows a revoked token greyed and says revoked, with nothing to rotate or edit', async () => {
    const { w } = await open({ tokens: [token({ revoked_at: '2027-01-02T00:00:00Z' })] })
    const li = w.find('ul.list > li')
    expect(li.classes()).toContain('revoked')
    expect(li.find('.state').text()).toBe('revoked')
    expect(li.findAll('button').map((b) => b.text())).toEqual(['Activity'])
    expect(li.text()).toContain('Never used.')
    w.unmount()
  })

  it('asks before it revokes, and says that it takes effect at the next call', async () => {
    const state = { tokens: [token()] }
    const { w, calls } = await open(state, (m, p) => {
      if (m === 'DELETE' && p === '/tokens/1') {
        state.tokens = [token({ revoked_at: '2027-01-02T00:00:00Z' })]
        return new Response(null, { status: 204 })
      }
    })
    await button(w, 'Revoke Laptop').trigger('click')
    expect(calls).not.toContain('DELETE /tokens/1')
    expect(w.text()).toContain('It takes effect at the next call the token makes.')
    await button(w, 'Revoke “Laptop”').trigger('click')
    await flushPromises()
    expect(calls).toContain('DELETE /tokens/1')
    expect(w.find('ul.list > li .state').text()).toBe('revoked')
    expect(w.find('[role="status"]').text()).toContain('stops working at its next call')
    w.unmount()
  })

  it('revokes all of them after a confirmation', async () => {
    const state = { tokens: [token(), token({ id: 2, name: 'Phone' })] }
    const { w, calls } = await open(state, (m, p) => {
      if (m === 'POST' && p === '/tokens/revoke-all') {
        state.tokens = state.tokens.map((t) => ({ ...t, revoked_at: '2027-01-02T00:00:00Z' }))
        return json({ revoked: 2 })
      }
    })
    await button(w, 'Revoke all…').trigger('click')
    expect(w.text()).toContain('Revoke all 2 tokens?')
    await button(w, 'Revoke all').trigger('click')
    await flushPromises()
    expect(calls).toContain('POST /tokens/revoke-all')
    expect(w.find('[role="status"]').text()).toBe('Revoked 2 tokens. They stop working at their next call.')
    w.unmount()
  })

  it('makes a token and shows its secret in its own window, and nowhere in the list', async () => {
    vi.stubGlobal('navigator', { clipboard: { writeText: vi.fn(async () => {}) } })
    const state = { tokens: [] as object[] }
    let sent: unknown
    const { w } = await open(state, (m, p, body) => {
      if (m === 'POST' && p === '/tokens') {
        sent = body
        state.tokens = [token()]
        return json({ ...token(), secret: 'frk_pat_ab12secretsecret' }, 201)
      }
    })
    await button(w, 'Make a token…').trigger('click')
    await w.find('input[type="text"]').setValue('Laptop')
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(sent).toMatchObject({ name: 'Laptop', scopes: ['mail:search'], expires_in_days: 30 })
    const secretDialog = w.findAll('dialog')[1]!
    expect(secretDialog.attributes('open')).toBeDefined()
    expect(secretDialog.text()).toContain('frk_pat_ab12secretsecret')
    expect(secretDialog.text()).toContain('https://mail.test/mcp')
    expect(w.find('ul.list').text()).not.toContain('secretsecret')
    // Closing drops it.
    await secretDialog.find('button.small').trigger('click')
    await flushPromises()
    await secretDialog.findAll('button').find((b) => b.text() === 'Done')!.trigger('click')
    expect(w.html()).not.toContain('secretsecret')
    expect(w.text()).toContain('Made the token “Laptop”.')
    w.unmount()
  })

  it('shows the calls of a token, and marks the ones that failed', async () => {
    const { w } = await open({ tokens: [token()] }, (m, p) => {
      if (m === 'GET' && p === '/tokens/1/activity') {
        return json({
          calls: [
            { at: new Date().toISOString(), tool: 'search_messages', summary: 'query=invoice', results: 4, latency_ms: 31, ok: true },
            { at: new Date().toISOString(), tool: 'get_message', summary: 'id=9', latency_ms: 5, ok: false, error: 'outside the limits of this token' },
          ],
        })
      }
    })
    await button(w, 'Activity of Laptop').trigger('click')
    await flushPromises()
    const rows = w.findAll('tbody tr')
    expect(rows).toHaveLength(2)
    expect(rows[0]!.text()).toContain('search_messages')
    expect(rows[0]!.text()).toContain('31 ms')
    expect(rows[1]!.classes()).toContain('failed')
    expect(rows[1]!.text()).toContain('Failed: outside the limits of this token')
    await button(w, 'Back to the tokens').trigger('click')
    expect(w.find('ul.list').exists()).toBe(true)
    w.unmount()
  })

  it('says the activity is empty for a token that made no call', async () => {
    const { w } = await open({ tokens: [token()] }, (m, p) => (m === 'GET' && p === '/tokens/1/activity' ? json({ calls: [] }) : undefined))
    await button(w, 'Activity of Laptop').trigger('click')
    await flushPromises()
    expect(w.text()).toContain('This token has not made a call yet.')
    w.unmount()
  })

  it('rotates a token and shows the new secret', async () => {
    const { w } = await open({ tokens: [token()] }, (m, p) => (m === 'POST' && p === '/tokens/1/rotate' ? json({ ...token(), secret: 'frk_pat_newnewnew' }) : undefined))
    await button(w, 'Rotate Laptop').trigger('click')
    await flushPromises()
    expect(w.findAll('dialog')[1]!.text()).toContain('New secret for “Laptop”')
    expect(w.findAll('dialog')[1]!.text()).toContain('frk_pat_newnewnew')
    w.unmount()
  })

  it('edits a token and sends what changed', async () => {
    let sent: unknown
    const { w } = await open({ tokens: [token({ scopes: ['mail:search', 'organize:write'] })] }, (m, p, body) => {
      if (m === 'PATCH' && p === '/tokens/1') return (sent = body), json(token({ name: 'Renamed' }))
    })
    await button(w, 'Edit Laptop').trigger('click')
    await w.find('input[type="text"]').setValue('Renamed')
    await w.find('input[value="organize:write"]').setValue(false)
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(sent).toEqual({ name: 'Renamed', scopes: ['mail:search'], restrictions: {} })
    expect(w.text()).toContain('Saved “Renamed”.')
    w.unmount()
  })

  it('shows what the server said when something fails', async () => {
    const { w } = await open({ tokens: [token()] }, (m, p) => (m === 'POST' && p === '/tokens/1/rotate' ? json({ type: 'about:blank#validation', status: 404, detail: 'There is no such token.' }, 404) : undefined))
    await button(w, 'Rotate Laptop').trigger('click')
    await flushPromises()
    expect(w.find('[role="alert"]').text()).toBe('There is no such token.')
    w.unmount()
  })
})
