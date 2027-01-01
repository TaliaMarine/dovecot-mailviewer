import { describe, expect, it, vi } from 'vitest'
import { createApi } from '@/api/client'
import { canThumbnail, downloadHref, sentText, sizeText, useShelf, type ShelfItem } from './useShelf'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const sha = (c: string) => c.repeat(64)
const latest = { id: 9, message_id: 'msg_abc', attachment_index: 1, filename: 'a.pdf', subject: 'S', from: {}, received_at: 'x' }
const item = (c: string, extra: object = {}): ShelfItem =>
  ({ sha256: sha(c), filename: `${c}.pdf`, other_names: [], mime: 'application/pdf', kind: 'pdf', ext: 'pdf', size_bytes: 1000, copies: 2, threads: 1, first_at: 'x', last_at: 'y', latest, previewable: false, ...extra }) as ShelfItem
const facets = { kinds: [], exts: [], sizes: [], senders: [], years: [] }

function server(answer: (path: string, search: URLSearchParams) => Response | undefined) {
  const calls: string[] = []
  const f = vi.fn(async (req: Request) => {
    const url = new URL(req.url)
    const path = url.pathname.replace('/api/v1', '')
    calls.push(`${req.method} ${path}${url.search}`)
    return answer(path, url.searchParams) ?? json({ detail: 'no route' }, 404)
  })
  return { client: createApi(f as unknown as typeof fetch), calls }
}

describe('what the shelf says', () => {
  it('counts copies and conversations in words', () => {
    expect(sentText(1, 1)).toBe('sent once')
    expect(sentText(3, 1)).toBe('sent 3 times in one conversation')
    expect(sentText(7, 4)).toBe('sent 7 times in 4 conversations')
  })
  it('writes sizes in the unit a person reads', () => {
    expect(sizeText(900)).toBe('900 B')
    expect(sizeText(20 * 1024)).toBe('20 KB')
    expect(sizeText(3.4 * 1024 * 1024)).toBe('3.4 MB')
    expect(sizeText(40 * 1024 * 1024)).toBe('40 MB')
  })
})

describe('what the gallery may draw', () => {
  it('draws only small pictures that cannot run, and only those that can be downloaded', () => {
    const base = { previewable: true, size_bytes: 1000, latest }
    expect(canThumbnail(base)).toBe(true)
    expect(canThumbnail({ ...base, previewable: false })).toBe(false) // an SVG or a PDF
    expect(canThumbnail({ ...base, size_bytes: 5 * 1024 * 1024 })).toBe(false)
    expect(canThumbnail({ ...base, latest: { ...latest, message_id: undefined } })).toBe(false)
  })
  it('downloads through the reader endpoint, with the id escaped', () => {
    expect(downloadHref({ message_id: 'msg_a/b', attachment_index: 2 })).toBe('/api/v1/messages/msg_a%2Fb/attachments/2')
    expect(downloadHref({ message_id: undefined, attachment_index: 2 })).toBeNull()
  })
})

describe('the shelf', () => {
  it('loads a page with its counts and facets, and asks with the query, the filters and the order', async () => {
    const { client, calls } = server((p) =>
      p === '/attachments' ? json({ items: [item('a')], total: 1, pending: 2, facets: { ...facets, kinds: [{ key: 'pdf', count: 1 }] } }) : undefined)
    const s = useShelf(client)
    s.query.value = ' from:carol '
    s.name.value = 'contr'
    s.sort.value = 'copies'
    s.filter.value = { kind: 'pdf', ext: 'pdf', size: 'small', sender: 'c@x.test', year: 2025 }
    await s.load()
    for (const part of ['q=from%3Acarol', 'name=contr', 'sort=copies', 'kind=pdf', 'ext=pdf', 'size=small', 'sender=c%40x.test', 'year=2025']) expect(calls[0]).toContain(part)
    expect(s.items.value).toHaveLength(1)
    expect(s.total.value).toBe(1)
    expect(s.pending.value).toBe(2)
    expect(s.facets.value.kinds).toEqual([{ key: 'pdf', count: 1 }])
  })

  it('pages on with the cursor and stops at the end', async () => {
    const { client, calls } = server((p, q) =>
      p === '/attachments' ? (q.get('cursor') ? json({ items: [item('b')], total: 2, pending: 0, facets }) : json({ items: [item('a')], total: 2, pending: 0, facets, next_cursor: 'k1' })) : undefined)
    const s = useShelf(client)
    await s.load()
    await s.more()
    expect(s.items.value.map((i) => i.sha256[0])).toEqual(['a', 'b'])
    await s.more()
    expect(calls).toHaveLength(2)
    expect(calls[1]).toContain('cursor=k1')
  })

  it('a facet chosen twice is cleared, and clearing all reads the shelf again', async () => {
    const { client, calls } = server((p) => (p === '/attachments' ? json({ items: [], total: 0, pending: 0, facets }) : undefined))
    const s = useShelf(client)
    await s.toggle('kind', 'image')
    expect(s.filter.value.kind).toBe('image')
    expect(s.filtered()).toBe(true)
    await s.toggle('kind', 'image')
    expect(s.filter.value.kind).toBe('')
    await s.toggle('year', 2024)
    expect(s.filter.value.year).toBe(2024)
    await s.toggle('year', 2024)
    expect(s.filter.value.year).toBeNull()
    await s.toggle('ext', 'png')
    s.name.value = 'x'
    await s.clearFilters()
    expect(s.filtered()).toBe(false)
    expect(calls.at(-1)).not.toContain('ext=')
    expect(calls.at(-1)).not.toContain('name=')
  })

  it('uses 48 to a page in the gallery', async () => {
    const { client, calls } = server((p) => (p === '/attachments' ? json({ items: [], total: 0, pending: 0, facets }) : undefined))
    const s = useShelf(client)
    s.view.value = 'gallery'
    await s.load()
    expect(calls[0]).toContain('limit=48')
  })

  it('says what went wrong and keeps the page it had', async () => {
    let fail = false
    const { client } = server((p) => (p === '/attachments' ? (fail ? json({ type: 'about:blank#internal', status: 500, detail: '' }, 500) : json({ items: [item('a')], total: 1, pending: 0, facets })) : undefined))
    const s = useShelf(client)
    await s.load()
    fail = true
    await s.load()
    expect(s.error.value?.status).toBe(500)
    expect(s.items.value).toHaveLength(1)
  })

  it('lists every message that carried a file', async () => {
    const { client, calls } = server((p) => (p.endsWith('/messages') ? json({ messages: [latest, { ...latest, id: 10 }] }) : undefined))
    const s = useShelf(client)
    await s.openCarriers(item('a'))
    expect(calls[0]).toContain(`/attachments/${sha('a')}/messages`)
    expect(s.carriers.value).toHaveLength(2)
    expect(s.carriersOf.value?.sha256).toBe(sha('a'))
    s.closeCarriers()
    expect(s.carriersOf.value).toBeNull()
    expect(s.carriers.value).toEqual([])
  })
})
