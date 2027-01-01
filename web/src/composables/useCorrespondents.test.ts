import { describe, expect, it, vi } from 'vitest'
import { createApi } from '@/api/client'
import { fromQuery, monthBars, orgQuery, replyTime, toQuery, useCorrespondents } from './useCorrespondents'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const person = (address: string, extra: object = {}) => ({
  address, name: 'Carol', domain: 'other.test', received: 3, sent: 1, first_at: 'x', last_at: 'y', vip: false, from_search: `from:${address}`, to_search: `to:${address}`, ...extra,
})

function server(answer: (method: string, path: string, search: URLSearchParams) => Response | undefined) {
  const calls: string[] = []
  const f = vi.fn(async (req: Request) => {
    const url = new URL(req.url)
    const path = decodeURIComponent(url.pathname.replace('/api/v1', ''))
    calls.push(`${req.method} ${path}${url.search}`)
    return answer(req.method, path, url.searchParams) ?? json({ detail: 'no route' }, 404)
  })
  return { client: createApi(f as unknown as typeof fetch), calls }
}

describe('the searches a person card links to', () => {
  it('writes them as the search language reads them', () => {
    expect(fromQuery('a@b.test')).toBe('from:a@b.test')
    expect(toQuery('a@b.test')).toBe('to:a@b.test')
    expect(orgQuery('b.test')).toBe('from:@b.test')
  })
})

describe('reply times', () => {
  it('says them in the unit a person uses', () => {
    expect(replyTime(20)).toBe('under a minute')
    expect(replyTime(60)).toBe('1 minute')
    expect(replyTime(3 * 3600)).toBe('3 hours')
    expect(replyTime(86400)).toBe('1 day')
    expect(replyTime(2.4 * 86400)).toBe('2 days')
    expect(replyTime(undefined)).toBe('not known')
    expect(replyTime(null)).toBe('not known')
  })
})

describe('the monthly bars', () => {
  it('scale to the busiest month of either direction and always show a month that has mail', () => {
    expect(monthBars([{ received: 10, sent: 0 }, { received: 1, sent: 5 }], 20)).toEqual([{ received: 20, sent: 0 }, { received: 2, sent: 10 }])
    expect(monthBars([{ received: 0, sent: 0 }], 20)).toEqual([{ received: 0, sent: 0 }])
    expect(monthBars([], 20)).toEqual([])
  })
})

describe('the list of people', () => {
  it('loads a page, asks with the search, order and VIP filter, and pages on', async () => {
    const { client, calls } = server((m, p, q) => {
      if (m !== 'GET' || p !== '/correspondents') return undefined
      if (q.get('cursor') === 'c2') return json({ correspondents: [person('dave@example.test')], total: 2 })
      return json({ correspondents: [person('carol@other.test')], total: 2, next_cursor: 'c2' })
    })
    const c = useCorrespondents(client)
    c.search.value = '  car '
    c.sort.value = 'recent'
    c.vipOnly.value = true
    c.org.value = 'other.test'
    await c.load()
    expect(calls[0]).toContain('org=other.test')
    expect(calls[0]).toContain('search=car')
    expect(calls[0]).toContain('sort=recent')
    expect(calls[0]).toContain('vip=true')
    expect(c.people.value.map((p) => p.address)).toEqual(['carol@other.test'])
    expect(c.total.value).toBe(2)
    await c.more()
    expect(c.people.value.map((p) => p.address)).toEqual(['carol@other.test', 'dave@example.test'])
    expect(c.next.value).toBe('')
    await c.more() // the end: nothing more is asked
    expect(calls).toHaveLength(2)
  })

  it('drops an answer that is no longer the latest', async () => {
    let release: (r: Response) => void = () => {}
    let n = 0
    const { client } = server((_m, p) => {
      if (p !== '/correspondents') return undefined
      return n++ === 0 ? (new Promise<Response>((r) => (release = r)) as unknown as Response) : json({ correspondents: [person('new@x.test')], total: 1 })
    })
    const c = useCorrespondents(client)
    const first = c.load()
    await c.load()
    release(json({ correspondents: [person('old@x.test')], total: 1 }))
    await first
    expect(c.people.value.map((p) => p.address)).toEqual(['new@x.test'])
    expect(c.loading.value).toBe(false)
  })

  it('lists organisations on the other tab', async () => {
    const { client, calls } = server((_m, p) => (p === '/organisations' ? json({ organisations: [{ domain: 'other.test', people: 2, received: 3, sent: 1, vips: 0, first_at: 'x', last_at: 'y', from_search: 'from:@other.test' }], total: 1 }) : undefined))
    const c = useCorrespondents(client)
    c.tab.value = 'organisations'
    await c.load()
    expect(calls[0]).toContain('/organisations')
    expect(c.orgs.value.map((o) => o.domain)).toEqual(['other.test'])
  })

  it('says what went wrong and keeps what it had', async () => {
    let fail = false
    const { client } = server((_m, p) => (p === '/correspondents' ? (fail ? json({ type: 'about:blank#internal', status: 500, detail: '' }, 500) : json({ correspondents: [person('a@b.test')], total: 1 })) : undefined))
    const c = useCorrespondents(client)
    await c.load()
    fail = true
    await c.load()
    expect(c.error.value?.status).toBe(500)
    expect(c.people.value).toHaveLength(1)
  })
})

describe('a person card and the VIP mark', () => {
  const card = (address: string, vip = false) => ({
    address, domain: 'other.test', names: [{ name: 'Carol', count: 2 }], aliases: [], received: 3, sent: 1, first_at: 'x', last_at: 'y', threads: 1, monthly: [],
    shared_files: 0, shared_attachments: 0, vip, from_search: `from:${address}`, to_search: `to:${address}`,
  })

  it('opens a card, with the address in the path as written', async () => {
    const { client, calls } = server((_m, p) => (p.startsWith('/correspondents/') ? json(card('carol@other.test')) : undefined))
    const c = useCorrespondents(client)
    await c.open('carol@other.test')
    expect(c.card.value?.address).toBe('carol@other.test')
    expect(calls[0]).toBe('GET /correspondents/carol@other.test')
    c.closeCard()
    expect(c.card.value).toBeNull()
  })

  it('says so when nobody has that address', async () => {
    const { client } = server(() => json({ type: 'about:blank#not-found', status: 404, detail: 'Nobody.' }, 404))
    const c = useCorrespondents(client)
    await c.open('x@y.test')
    expect(c.card.value).toBeNull()
    expect(c.cardError.value?.status).toBe(404)
  })

  it('marks at once in the card and the list, and puts the mark back when the server refuses', async () => {
    let refuse = false
    const { client, calls } = server((_m, p) => {
      if (p === '/correspondents') return json({ correspondents: [person('carol@other.test')], total: 1 })
      if (p === '/correspondents/carol@other.test') return json(card('carol@other.test'))
      if (p === '/correspondents/carol@other.test/vip') return refuse ? json({ type: 'about:blank#internal', status: 500, detail: '' }, 500) : new Response(null, { status: 204 })
      return undefined
    })
    const c = useCorrespondents(client)
    await c.load()
    await c.open('carol@other.test')
    expect(await c.setVip('carol@other.test', true)).toBe(true)
    expect(c.card.value?.vip).toBe(true)
    expect(c.people.value[0]?.vip).toBe(true)
    expect(calls.at(-1)).toBe('PUT /correspondents/carol@other.test/vip')
    refuse = true
    expect(await c.setVip('carol@other.test', false)).toBe(false)
    expect(c.card.value?.vip).toBe(true)
    expect(c.people.value[0]?.vip).toBe(true)
    expect(c.error.value?.status).toBe(500)
  })

  it('takes a person off the list when the list is of VIPs and the mark is taken away', async () => {
    const { client } = server((m, p) => {
      if (p === '/correspondents' && m === 'GET') return json({ correspondents: [person('carol@other.test', { vip: true })], total: 1 })
      if (p.endsWith('/vip')) return new Response(null, { status: 204 })
      return undefined
    })
    const c = useCorrespondents(client)
    c.vipOnly.value = true
    await c.load()
    await c.setVip('carol@other.test', false)
    expect(c.people.value).toEqual([])
  })
})
