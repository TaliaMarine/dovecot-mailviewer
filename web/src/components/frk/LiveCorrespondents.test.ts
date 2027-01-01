import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import LiveCorrespondents from './LiveCorrespondents.vue'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const person = { address: 'carol@other.test', name: 'Carol Jones', domain: 'other.test', received: 4, sent: 2, first_at: '2025-01-05T09:00:00Z', last_at: '2025-05-01T09:00:00Z', vip: false }
const card = (vip: boolean) => ({
  address: 'carol@other.test', domain: 'other.test', names: [{ name: 'Carol Jones', count: 4 }], aliases: ['carol.work@acme.test'], received: 4, sent: 2,
  first_at: '2025-01-05T09:00:00Z', last_at: '2025-05-01T09:00:00Z', threads: 3, monthly: [{ month: '2025-04', received: 1, sent: 0 }, { month: '2025-05', received: 3, sent: 2 }],
  shared_files: 1, shared_attachments: 2, my_reply_secs: 7200, vip,
})

function stub() {
  const calls: string[] = []
  let vip = false
  vi.stubGlobal('fetch', vi.fn(async (req: Request) => {
    const url = new URL(req.url)
    const path = decodeURIComponent(url.pathname.replace('/api/v1', ''))
    calls.push(`${req.method} ${path}${url.search}`)
    if (path === '/correspondents') return json({ correspondents: [{ ...person, vip }], total: 1 })
    if (path === '/correspondents/carol@other.test') return json(card(vip))
    if (path === '/correspondents/carol@other.test/vip') {
      vip = req.method === 'PUT'
      return new Response(null, { status: 204 })
    }
    if (path === '/organisations') return json({ organisations: [{ domain: 'other.test', people: 2, received: 5, sent: 3, vips: 0, first_at: 'x', last_at: '2025-05-01T09:00:00Z' }], total: 1 })
    return json({ detail: 'no route' }, 404)
  }))
  return calls
}
afterEach(() => vi.unstubAllGlobals())

describe('the people view', () => {
  it('lists people with their counts, and opens a card with the facts and the links to search', async () => {
    const calls = stub()
    const w = mount(LiveCorrespondents)
    await flushPromises()
    expect(w.find('.rows').text()).toContain('Carol Jones')
    expect(w.find('.rows').text()).toContain('4 received, 2 sent')
    await w.find('.row').trigger('click')
    await flushPromises()
    expect(calls).toContain('GET /correspondents/carol@other.test')
    const card = w.find('article.card')
    expect(card.text()).toContain('You reply in')
    expect(card.text()).toContain('2 hours')
    expect(card.text()).toContain('They reply in')
    expect(card.text()).toContain('not known')
    expect(card.text()).toContain('carol.work@acme.test')
    expect(card.find('svg.spark').attributes('aria-label')).toContain('2025-04 to 2025-05')
    await card.findAll('button.act').find((b) => b.text() === 'Mail from them')!.trigger('click')
    await card.findAll('button.act').find((b) => b.text() === 'Mail to them')!.trigger('click')
    await card.findAll('button.act').find((b) => b.text().startsWith('Everyone at'))!.trigger('click')
    expect(w.emitted('search')).toEqual([['from:carol@other.test'], ['to:carol@other.test'], ['from:@other.test']])
  })

  it('marks a VIP from the card, and the list shows it', async () => {
    const calls = stub()
    const w = mount(LiveCorrespondents)
    await flushPromises()
    await w.find('.row').trigger('click')
    await flushPromises()
    const btn = w.find('button.vipbtn')
    expect(btn.attributes('aria-pressed')).toBe('false')
    await btn.trigger('click')
    await flushPromises()
    expect(calls).toContain('PUT /correspondents/carol@other.test/vip')
    expect(w.find('button.vipbtn').attributes('aria-pressed')).toBe('true')
    expect(w.find('.rows').text()).toContain('VIP')
  })

  it('shows organisations, and choosing one lists its people', async () => {
    const calls = stub()
    const w = mount(LiveCorrespondents)
    await flushPromises()
    await w.findAll('.seg button').find((b) => b.text() === 'Organisations')!.trigger('click')
    await flushPromises()
    expect(w.find('.rows').text()).toContain('other.test')
    await w.find('.row').trigger('click')
    await flushPromises()
    expect(calls.at(-1)).toContain('/correspondents')
    expect(calls.at(-1)).toContain('org=other.test')
    expect(w.find('.chip').text()).toContain('At other.test')
  })
})
