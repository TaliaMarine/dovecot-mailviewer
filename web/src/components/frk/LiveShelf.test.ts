import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import LiveShelf from './LiveShelf.vue'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const latest = (name: string, idx = 0) => ({ id: 1, message_id: 'msg_x', attachment_index: idx, filename: name, subject: 'Hello', from: { address: 'carol@other.test' }, received_at: '2025-05-01T09:00:00Z' })
const file = (c: string, name: string, extra: object = {}) => ({
  sha256: c.repeat(64), filename: name, other_names: [], mime: 'application/octet-stream', kind: 'other', ext: name.split('.').pop(), size_bytes: 2000, copies: 3, threads: 2,
  first_at: '2025-05-01T09:00:00Z', last_at: '2025-05-01T09:00:00Z', latest: latest(name), previewable: false, ...extra,
})
const facets = { kinds: [{ key: 'pdf', count: 1 }], exts: [], sizes: [], senders: [], years: [] }

function stub(items: unknown[], carriers: unknown[] = []) {
  const calls: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (req: Request) => {
    const url = new URL(req.url)
    calls.push(url.pathname.replace('/api/v1', '') + url.search)
    if (url.pathname.endsWith('/messages')) return json({ messages: carriers })
    return json({ items, total: items.length, pending: 0, facets })
  }))
  return calls
}
afterEach(() => vi.unstubAllGlobals())

describe('the attachment shelf', () => {
  it('lists each file once with how often it was sent, and a PDF is opened, not drawn', async () => {
    stub([file('a', 'contract.pdf', { mime: 'application/pdf', kind: 'pdf' })])
    const w = mount(LiveShelf)
    await flushPromises()
    expect(w.text()).toContain('contract.pdf')
    expect(w.text()).toContain('sent 3 times in 2 conversations')
    const open = w.find('a.act')
    expect(open.text()).toContain('Open')
    expect(open.attributes('href')).toBe('/api/v1/messages/msg_x/attachments/0')
    expect(w.find('img').exists()).toBe(false)
  })

  it('draws a small picture in the gallery, and never an SVG, a big picture or anything that is not a picture', async () => {
    stub([
      file('a', 'logo.png', { mime: 'image/png', kind: 'image', previewable: true }),
      file('b', 'icon.svg', { mime: 'image/svg+xml', kind: 'image', previewable: false }),
      file('c', 'huge.jpg', { mime: 'image/jpeg', kind: 'image', previewable: true, size_bytes: 9 * 1024 * 1024 }),
      file('d', 'contract.pdf', { mime: 'application/pdf', kind: 'pdf' }),
    ])
    const w = mount(LiveShelf)
    await flushPromises()
    await w.findAll('.seg button').find((b) => b.text() === 'Gallery')!.trigger('click')
    await flushPromises()
    const imgs = w.findAll('img')
    expect(imgs).toHaveLength(1)
    expect(imgs[0]!.attributes('src')).toBe('/api/v1/messages/msg_x/attachments/0')
    expect(imgs[0]!.attributes('referrerpolicy')).toBe('no-referrer')
    expect(w.html()).not.toContain('<svg-')
    expect(w.findAll('.tile')).toHaveLength(4)
    expect(w.text()).toContain('.svg')
  })

  it('asks with the query and a facet, and jumps to the message', async () => {
    const calls = stub([file('a', 'contract.pdf', { mime: 'application/pdf', kind: 'pdf' })])
    const w = mount(LiveShelf)
    await flushPromises()
    await w.find('input[type="search"]').setValue('from:carol')
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(calls.at(-1)).toContain('q=from%3Acarol')
    await w.find('.facets .item').trigger('click')
    await flushPromises()
    expect(calls.at(-1)).toContain('kind=pdf')
    expect(w.find('.facets .item').attributes('aria-pressed')).toBe('true')
    await w.findAll('button.act').find((b) => b.text().startsWith('Open message'))!.trigger('click')
    expect(w.emitted('jump')).toEqual([['msg_x']])
  })

  it('lists every message that carried a file', async () => {
    const calls = stub([file('a', 'contract.pdf', { kind: 'pdf' })], [latest('contract.pdf'), { ...latest('contract-signed.pdf', 1), id: 2 }])
    const w = mount(LiveShelf)
    await flushPromises()
    await w.findAll('button.act').find((b) => b.text().startsWith('All 3'))!.trigger('click')
    await flushPromises()
    expect(calls.at(-1)).toContain(`/attachments/${'a'.repeat(64)}/messages`)
    const panel = w.find('aside.carriers')
    expect(panel.text()).toContain('contract-signed.pdf')
    expect(panel.findAll('li')).toHaveLength(2)
  })

  it('says when the attachments of some messages are not read yet', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json({ items: [], total: 0, pending: 7, facets })))
    const w = mount(LiveShelf)
    await flushPromises()
    expect(w.text()).toContain('still being read')
    expect(w.text()).toContain('No attachment matches')
  })
})
