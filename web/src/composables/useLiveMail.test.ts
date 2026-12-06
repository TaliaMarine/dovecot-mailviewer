import { describe, expect, it, vi } from 'vitest'
import { createApi, setCsrfToken } from '@/api/client'
import { folderLabel, sortMailboxes, useLiveMail, type MailboxInfo } from './useLiveMail'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const problem = (slug: string, status: number, detail = '') => json({ type: `about:blank#${slug}`, title: 't', status, detail }, status)

const row = (n: number, extra: object = {}) => ({
  id: `msg_${n}`, subject: `Subject ${n}`, from: [{ name: `Sender ${n}`, address: `s${n}@x.example` }], date: '2026-12-01T10:00:00Z',
  arrived: '2026-12-01T10:00:00Z', seen: n % 2 === 0, flagged: false, answered: false, has_attachments: n % 3 === 0, size: 100, ...extra,
})

type Handler = (url: URL) => Response | Promise<Response>
function server(handler: Handler) {
  const f = vi.fn(async (req: Request) => handler(new URL(req.url)))
  return { client: createApi(f as unknown as typeof fetch), calls: f }
}

describe('folders', () => {
  const box = (name: string, extra: Partial<MailboxInfo> = {}): MailboxInfo => ({ name, delimiter: '/', selectable: true, messages: 0, unseen: 0, ...extra })

  it('puts the inbox first, then folders with a job, then the rest by name', () => {
    const names = sortMailboxes([box('Receipts'), box('Trash', { special_use: 'trash' }), box('Archive', { special_use: 'archive' }), box('inbox'), box('Projects/Ghent'), box('Sent', { special_use: 'sent' }), box('Projects')]).map((m) => m.name)
    expect(names).toEqual(['inbox', 'Sent', 'Archive', 'Trash', 'Projects', 'Projects/Ghent', 'Receipts'])
  })

  it('shows the last part of a nested folder name, indented by depth', () => {
    expect(folderLabel({ name: 'Projects/Ghent', delimiter: '/' })).toEqual({ depth: 1, label: 'Ghent' })
    expect(folderLabel({ name: 'INBOX', delimiter: '/' })).toEqual({ depth: 0, label: 'INBOX' })
    expect(folderLabel({ name: 'Flat', delimiter: undefined })).toEqual({ depth: 0, label: 'Flat' })
  })

  it('opens INBOX by default, whatever its case, and falls back to a real folder', () => {
    const { client } = server(() => json({ items: [box('Archive', { special_use: 'archive' }), box('Inbox')] }))
    const m = useLiveMail(client)
    return m.loadMailboxes().then(() => expect(m.defaultFolder()).toBe('Inbox'))
  })
})

describe('the message list', () => {
  it('loads a page and then appends the next one', async () => {
    const { client, calls } = server((u) =>
      u.searchParams.get('cursor') ? json({ items: [row(3), row(4)], total: 4 }) : json({ items: [row(1), row(2)], total: 4, next_cursor: 'c1' }),
    )
    const m = useLiveMail(client)
    await m.openFolder('INBOX')
    expect(m.rows.value.map((r) => r.id)).toEqual(['msg_1', 'msg_2'])
    expect(m.hasMore.value).toBe(true)
    await m.loadMore()
    expect(m.rows.value.map((r) => r.id)).toEqual(['msg_1', 'msg_2', 'msg_3', 'msg_4'])
    expect(m.hasMore.value).toBe(false)
    expect(new URL(calls.mock.calls[1]![0].url).searchParams.get('cursor')).toBe('c1')
    await m.loadMore() // nothing more: no request
    expect(calls).toHaveBeenCalledTimes(2)
  })

  it('maps rows for the list, with the server flags kept as they are', async () => {
    const { client } = server(() => json({ items: [row(3, { subject: '', from: [] })], total: 1 }))
    const m = useLiveMail(client)
    await m.openFolder('INBOX')
    expect(m.rows.value[0]).toMatchObject({ id: 'msg_3', subject: '(no subject)', fromName: '(unknown sender)', hasAttachments: true, seen: false })
    expect(m.rows.value[0]!.date).toBe(Date.parse('2026-12-01T10:00:00Z'))
  })

  it('does not request a second page while one is loading', async () => {
    let release!: () => void
    const gate = new Promise<void>((r) => (release = r))
    const { client, calls } = server(async (u) => {
      if (u.searchParams.get('cursor')) await gate
      return u.searchParams.get('cursor') ? json({ items: [row(9)], total: 9 }) : json({ items: [row(1)], total: 9, next_cursor: 'c' })
    })
    const m = useLiveMail(client)
    await m.openFolder('INBOX')
    const a = m.loadMore()
    const b = m.loadMore()
    release()
    await Promise.all([a, b])
    expect(calls).toHaveBeenCalledTimes(2)
    expect(m.rows.value).toHaveLength(2)
  })

  it('drops the answer for a folder the person has already left', async () => {
    const releases: Record<string, () => void> = {}
    const { client } = server(async (u) => {
      const f = u.searchParams.get('mailbox')!
      await new Promise<void>((r) => (releases[f] = r))
      return json({ items: [row(f === 'Slow' ? 1 : 2)], total: 1 })
    })
    const m = useLiveMail(client)
    const slow = m.openFolder('Slow')
    const fast = m.openFolder('Fast')
    await vi.waitFor(() => expect(Object.keys(releases)).toHaveLength(2))
    releases.Fast!()
    await fast
    releases.Slow!() // arrives last, but is for the folder that is no longer open
    await slow
    expect(m.folder.value).toBe('Fast')
    expect(m.rows.value.map((r) => r.id)).toEqual(['msg_2'])
    expect(m.loadingList.value).toBe(false)
  })

  it('starts the folder again if it was renumbered while paging', async () => {
    let n = 0
    const { client } = server(() => {
      n++
      if (n === 2) return problem('mailbox-changed', 409)
      return json({ items: [row(n)], total: 5, next_cursor: 'c' })
    })
    const m = useLiveMail(client)
    await m.openFolder('INBOX')
    await m.loadMore()
    expect(m.listError.value).toBeNull()
    expect(m.rows.value.map((r) => r.id)).toEqual(['msg_3'])
  })

  it('says what is wrong, and when the mailbox needs connecting', async () => {
    let slug = 'mailbox-login-failed'
    const { client } = server(() => problem(slug, 409))
    const m = useLiveMail(client)
    await m.openFolder('INBOX')
    expect(m.listError.value?.slug).toBe('mailbox-login-failed')
    expect(m.connectNeeded.value).toBe('failed')
    slug = 'mailbox-unreachable'
    const m2 = useLiveMail(client)
    await m2.openFolder('INBOX')
    expect(m2.connectNeeded.value).toBeNull()
    expect(m2.listError.value?.slug).toBe('mailbox-unreachable')
  })

  it('reports an unreachable server instead of throwing', async () => {
    const m = useLiveMail(createApi((async () => Promise.reject(new TypeError('offline'))) as unknown as typeof fetch))
    await m.openFolder('INBOX')
    expect(m.listError.value?.slug).toBe('network')
    expect(m.loadingList.value).toBe(false)
    await m.loadMailboxes()
    expect(m.mailboxesError.value?.slug).toBe('network')
  })
})

describe('opening a message', () => {
  const detail = (id: string) => ({ id, mailbox: 'INBOX', subject: id, from: [], to: [], cc: [], reply_to: [], date: '2026-01-01T00:00:00Z', text: 't', remote_images_blocked: 0, attachments: [], size: 1 })

  it('shows the latest message when the person moves quickly', async () => {
    const releases: Record<string, () => void> = {}
    const { client } = server(async (u) => {
      const id = decodeURIComponent(u.pathname.split('/').pop()!)
      await new Promise<void>((r) => (releases[id] = r))
      return json(detail(id))
    })
    const m = useLiveMail(client)
    const a = m.select('msg_a')
    const b = m.select('msg_b')
    await vi.waitFor(() => expect(Object.keys(releases)).toHaveLength(2))
    releases.msg_b!()
    await b
    releases.msg_a!()
    await a
    expect(m.selectedId.value).toBe('msg_b')
    expect(m.message.value?.id).toBe('msg_b')
    expect(m.loadingMessage.value).toBe(false)
  })

  it('clears the message on deselect, and shows an error for a message that is gone', async () => {
    const { client } = server((u) => (u.pathname.endsWith('msg_gone') ? problem('message-not-found', 404) : json(detail('msg_ok'))))
    const m = useLiveMail(client)
    await m.select('msg_ok')
    expect(m.message.value).not.toBeNull()
    await m.select('msg_gone')
    expect(m.message.value).toBeNull()
    expect(m.messageError.value?.slug).toBe('message-not-found')
    await m.select(null)
    expect(m.messageError.value).toBeNull()
    expect(m.selectedId.value).toBeNull()
  })

  it('switching folders closes the open message', async () => {
    const { client } = server((u) => (u.pathname.includes('/messages/') ? json(detail('msg_1')) : json({ items: [], total: 0 })))
    const m = useLiveMail(client)
    await m.select('msg_1')
    await m.openFolder('Archive')
    expect(m.selectedId.value).toBeNull()
    expect(m.message.value).toBeNull()
  })
})

describe('remote images', () => {
  const detail = (extra: object = {}) => ({
    id: 'msg_1', mailbox: 'INBOX', subject: 's', from: [], to: [], cc: [], date: '2026-12-01T10:00:00Z', size: 10, attachments: [],
    remote_images_blocked: 2, remote_images_proxied: 0, sender: 'news@x.example', sender_images_allowed: false, ...extra,
  })

  it('asks for images only when the person chooses to, and keeps the message on screen meanwhile', async () => {
    const seen: string[] = []
    const { client } = server((u) => {
      seen.push(u.pathname + u.search)
      return json(detail(u.searchParams.get('remote_images') === 'true' ? { remote_images_blocked: 0, remote_images_proxied: 2 } : {}))
    })
    const m = useLiveMail(client)
    await m.select('msg_1')
    expect(seen).toEqual(['/api/v1/messages/msg_1']) // never by default
    expect(m.message.value?.remote_images_blocked).toBe(2)

    const pending = m.loadImages()
    expect(m.message.value).not.toBeNull() // no blank flash
    expect(m.loadingMessage.value).toBe(false)
    await pending
    expect(seen[1]).toBe('/api/v1/messages/msg_1?remote_images=true')
    expect(m.message.value?.remote_images_proxied).toBe(2)

    await m.select('msg_1') // opening it again is a new decision
    expect(seen[2]).toBe('/api/v1/messages/msg_1')
  })

  it('trusting a sender saves the choice (with the CSRF token), then shows the message with images', async () => {
    const calls: string[] = []
    const { client, calls: fetchMock } = server((u) => {
      calls.push(u.pathname + u.search)
      return u.pathname.includes('image-senders') ? new Response(null, { status: 204 }) : json(detail({ remote_images_blocked: 0, remote_images_proxied: 2, sender_images_allowed: true }))
    })
    setCsrfToken('tok')
    const m = useLiveMail(client)
    await m.select('msg_1')
    await m.setSenderTrusted('news@x.example', true)
    expect(calls).toEqual(['/api/v1/messages/msg_1', '/api/v1/image-senders/news%40x.example', '/api/v1/messages/msg_1?remote_images=true'])
    const put = fetchMock.mock.calls[1]![0]
    expect(put.method).toBe('PUT')
    expect(put.headers.get('X-CSRF-Token')).toBe('tok')
    expect(m.message.value?.sender_images_allowed).toBe(true)
  })

  it('forgetting a sender reloads the message WITHOUT images', async () => {
    const calls: string[] = []
    const { client, calls: fetchMock } = server((u) => {
      calls.push(u.pathname + u.search)
      return u.pathname.includes('image-senders') ? new Response(null, { status: 204 }) : json(detail())
    })
    const m = useLiveMail(client)
    await m.select('msg_1')
    await m.setSenderTrusted('news@x.example', false)
    expect(fetchMock.mock.calls[1]![0].method).toBe('DELETE')
    expect(calls[2]).toBe('/api/v1/messages/msg_1')
  })

  it('says why saving the choice failed and leaves the message alone', async () => {
    const { client } = server((u) => (u.pathname.includes('image-senders') ? problem('too-many-senders', 409) : json(detail())))
    const m = useLiveMail(client)
    await m.select('msg_1')
    await m.setSenderTrusted('news@x.example', true)
    expect(m.imageError.value?.slug).toBe('too-many-senders')
    expect(m.message.value?.remote_images_blocked).toBe(2)
  })
})
