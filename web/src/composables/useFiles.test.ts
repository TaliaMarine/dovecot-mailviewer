import { describe, expect, it, vi } from 'vitest'
import { createApi } from '@/api/client'
import { blankState, type FileDir, type FileEntry } from '@/files/state'
import { mergeDirs, useFiles } from './useFiles'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const problem = (detail: string, status = 400) => json({ type: 'about:blank', status, detail }, status)
const sha = (c: string) => c.repeat(64)
const dir = (path: string[], files = 1, extra: Partial<FileDir> = {}): FileDir =>
  ({ name: path[path.length - 1]!, path, files, messages: files, has_children: false, query: `tag:"${path.join('/')}/*"`, query_exact: true, ...extra })
const latest = (id: number) => ({ id, message_id: `msg_${id}`, attachment_index: 0, filename: 'a.pdf', subject: 'S', from: { address: 'a@x.test' }, received_at: '2025-01-01T00:00:00Z' })
const file = (c: string, id = 1): FileEntry =>
  ({ sha256: sha(c), filename: `${c}.pdf`, other_names: [], mime: 'application/pdf', kind: 'pdf', ext: 'pdf', size_bytes: 1000, copies: 2, threads: 1, first_at: 'x', last_at: 'y', latest: latest(id), labels: [], preview: 'pdf', paths: [] }) as FileEntry

/** A server with a small tree: Clients (Acme, Globex), Personal, and the pseudo directory. */
function server(opts: { files?: (q: URLSearchParams) => Response | undefined; dirs?: (path: string[], q: string) => Response | undefined } = {}) {
  const calls: string[] = []
  const f = vi.fn(async (req: Request) => {
    const url = new URL(req.url)
    const p = url.pathname.replace('/api/v1', '')
    calls.push(`${req.method} ${p}${url.search}`)
    if (p === '/files/dirs') {
      const path = url.searchParams.getAll('path')
      const q = url.searchParams.get('q') ?? ''
      const custom = opts.dirs?.(path, q)
      if (custom) return custom
      const key = path.join('/')
      const all: Record<string, FileDir[]> = {
        '': [dir(['Clients'], 9, { has_children: true }), dir(['Personal'], 2), dir(['(no label)'], 4, { pseudo: true, query: '-has:tag' })],
        Clients: [dir(['Clients', 'Acme'], 6, { has_children: true }), dir(['Clients', 'Globex'], 3)],
        'Clients/Acme': [dir(['Clients', 'Acme', 'Invoices'], 5)],
      }
      const kids = all[key] ?? []
      // With a scope only some directories have files.
      return json({ root: 'label', path, dirs: q ? kids.filter((d) => d.name !== 'Personal').map((d) => ({ ...d, files: 1 })) : kids })
    }
    if (p === '/files') {
      const custom = opts.files?.(url.searchParams)
      if (custom) return custom
      return json({ root: 'label', path: [], recursive: false, items: [file('a'), file('b', 2)], total: 2, pending: 0 })
    }
    if (p === '/search/parse') return json({ chips: [{ text: 'ext:pdf', from: 0, to: 7, negated: false, without: '', flipped: '' }] })
    if (p === '/attachments/{sha}/messages' || p.endsWith('/messages')) return json({ messages: [latest(1), latest(2)] })
    return json({ detail: 'no route' }, 404)
  })
  return { client: createApi(f as unknown as typeof fetch), calls }
}

describe('the directories', () => {
  it('reads the root, and every level on the way to a path from the address, one request for each, with the path as repeated parameters', async () => {
    const { client, calls } = server()
    const f = useFiles(client)
    await f.init({ ...blankState(), path: ['Clients', 'Acme'] })
    const dirs = calls.filter((c) => c.includes('/files/dirs'))
    expect(dirs.sort()).toEqual([
      'GET /files/dirs?root=label',
      'GET /files/dirs?root=label&path=Clients',
      'GET /files/dirs?root=label&path=Clients&path=Acme',
    ].sort())
    expect(f.rows.value.map((r) => `${r.level}:${r.dir.name}`)).toEqual(['1:Clients', '2:Acme', '3:Invoices', '2:Globex', '1:Personal', '1:(no label)'])
    expect(f.currentDir.value?.name).toBe('Acme')
    expect(f.where.value).toBe('Clients / Acme')
    expect(f.children.value.map((d) => d.name)).toEqual(['Invoices'])
  })

  it('opens and closes a directory, reading its children once', async () => {
    const { client, calls } = server()
    const f = useFiles(client)
    await f.init(blankState())
    expect(f.rows.value.map((r) => r.dir.name)).toEqual(['Clients', 'Personal', '(no label)'])
    await f.toggleDir(['Clients'], true)
    expect(f.rows.value.map((r) => r.dir.name)).toContain('Acme')
    await f.toggleDir(['Clients'], false)
    expect(f.rows.value.map((r) => r.dir.name)).not.toContain('Acme')
    await f.toggleDir(['Clients'])
    expect(calls.filter((c) => c.includes('path=Clients')).length).toBe(1)
  })

  it('keeps a directory that the scope left empty, dimmed at 0, by asking with and without the scope', async () => {
    const { client, calls } = server()
    const f = useFiles(client)
    await f.init({ ...blankState(), fq: 'ext:pdf' })
    const root = f.rows.value.map((r) => `${r.dir.name}:${r.dir.files}`)
    expect(root).toEqual(['Clients:1', 'Personal:0', '(no label):1'])
    expect(calls.filter((c) => c.includes('/files/dirs')).some((c) => c.includes('q=ext%3Apdf'))).toBe(true)
    expect(calls.filter((c) => c.includes('/files/dirs') && !c.includes('q=')).length).toBeGreaterThan(0)
  })

  it('reads the open directories again when the scope changes, and the files and the chips with them', async () => {
    const { client, calls } = server()
    const f = useFiles(client)
    await f.init({ ...blankState(), path: ['Clients'] })
    calls.length = 0
    await f.go({ fq: 'attachment:invoice' })
    expect(calls.filter((c) => c.includes('/files/dirs') && c.includes('q=attachment')).map((c) => c.replace(/\?.*?path/, '?path')).length).toBe(2) // the root and Clients
    expect(calls.some((c) => c.startsWith('GET /files?') && c.includes('q=attachment%3Ainvoice'))).toBe(true)
    expect(calls.some((c) => c.includes('/search/parse'))).toBe(true)
    expect(f.chips.value.map((c) => c.text)).toEqual(['ext:pdf'])
    await f.go({ fq: '' })
    expect(f.chips.value).toEqual([])
  })

  it('starts the tree over for a new root, and keeps the scope', async () => {
    const { client, calls } = server()
    const f = useFiles(client)
    await f.init({ ...blankState(), path: ['Clients'], fq: 'ext:pdf' })
    calls.length = 0
    await f.go({ root: 'person' })
    expect(f.state.value).toMatchObject({ root: 'person', path: [], fq: 'ext:pdf', file: '' })
    expect(calls.filter((c) => c.includes('/files/dirs')).every((c) => c.includes('root=person'))).toBe(true)
  })

  it('cuts a path that no longer exists to the nearest directory that does, and says so', async () => {
    const { client } = server()
    const f = useFiles(client)
    await f.init({ ...blankState(), path: ['Clients', 'Gone', 'Deeper'] })
    expect(f.state.value.path).toEqual(['Clients'])
    expect(f.notice.value).toBe('Clients / Gone is not there any more, so the nearest directory is open.')
    await f.go({ path: ['Personal'] })
    expect(f.notice.value).toBe('')
  })

  it('does not cut a path on the word of an answer that is not whole', async () => {
    // The question without the scope fails, so a directory that the scope left empty cannot be told from one that is gone.
    const { client } = server({ dirs: (_p, q) => (q ? undefined : problem('broken', 500)) })
    const f = useFiles(client)
    await f.init({ ...blankState(), path: ['Clients', 'Acme'], fq: 'ext:pdf' })
    expect(f.state.value.path).toEqual(['Clients', 'Acme'])
  })

  it('says when the tree could not be read, and keeps what it had', async () => {
    let fail = false
    const { client } = server({ dirs: () => (fail ? problem('down', 500) : undefined) })
    const f = useFiles(client)
    await f.init(blankState())
    fail = true
    await f.refresh()
    expect(f.treeError.value?.status).toBe(500)
    expect(f.rows.value.length).toBe(3)
  })
})

describe('mergeDirs', () => {
  it('keeps the unscoped directories, in their order, with no files where the scope left none', () => {
    const merged = mergeDirs([dir(['b'], 3)], [dir(['a'], 5, { has_children: true }), dir(['B'], 9)])
    expect(merged.map((d) => `${d.name}:${d.files}`)).toEqual(['a:0', 'b:3'])
    expect(merged[0]!.has_children).toBe(true)
  })
  it('is the scoped answer when there is no other', () => {
    expect(mergeDirs([dir(['a'], 1)], undefined).map((d) => d.name)).toEqual(['a'])
  })
})

describe('the files', () => {
  it('asks for the directory, its scope and its order, and at the top of a root lists the whole root', async () => {
    const { client, calls } = server()
    const f = useFiles(client)
    await f.init({ ...blankState(), fq: 'ext:pdf' })
    expect(calls.find((c) => c.startsWith('GET /files?'))).toBe('GET /files?root=label&recursive=true&q=ext%3Apdf&sort=recent&limit=50')
    calls.length = 0
    await f.go({ path: ['Clients', 'Acme, Inc/EU', 'été'] })
    const url = new URL('http://x/' + calls.find((c) => c.startsWith('GET /files?'))!.slice(4))
    expect(url.searchParams.getAll('path')).toEqual(['Clients', 'Acme, Inc/EU', 'été'])
    expect(url.searchParams.get('recursive')).toBeNull()
    await f.go({ recursive: true })
    expect(calls.filter((c) => c.startsWith('GET /files?')).pop()).toContain('recursive=true')
  })

  it('pages with the cursor and adds the next page to the list', async () => {
    const { client, calls } = server({
      files: (q) => (q.get('cursor') ? json({ root: 'label', path: [], recursive: true, items: [file('c', 3)], total: 3, pending: 0 }) : json({ root: 'label', path: [], recursive: true, items: [file('a'), file('b', 2)], total: 3, pending: 0, next_cursor: 'c1' })),
    })
    const f = useFiles(client)
    await f.init(blankState())
    expect(f.items.value).toHaveLength(2)
    expect(f.next.value).toBe('c1')
    await f.more()
    expect(f.items.value.map((i) => i.filename)).toEqual(['a.pdf', 'b.pdf', 'c.pdf'])
    expect(f.next.value).toBe('')
    expect(calls.filter((c) => c.includes('cursor=c1'))).toHaveLength(1)
    await f.more() // nothing left: no request
    expect(calls.filter((c) => c.includes('cursor=c1'))).toHaveLength(1)
  })

  it('reports how many messages are still being read', async () => {
    const { client } = server({ files: () => json({ root: 'label', path: [], recursive: true, items: [], total: 0, pending: 7 }) })
    const f = useFiles(client)
    await f.init(blankState())
    expect(f.pending.value).toBe(7)
    expect(f.announcement.value).toBe('0 files in Labels')
  })

  it('announces the directory and the count after a change', async () => {
    const { client } = server()
    const f = useFiles(client)
    await f.init({ ...blankState(), path: ['Clients', 'Acme'] })
    expect(f.announcement.value).toBe('2 files in Clients / Acme')
  })

  it('says a scope that the server refuses, and empties the list, but not the tree', async () => {
    const { client } = server({ files: (q) => (q.get('q') === 'from:' ? problem('Nothing after from:') : undefined) })
    const f = useFiles(client)
    await f.init(blankState())
    await f.go({ fq: 'from:' })
    expect(f.error.value).toMatchObject({ status: 400, detail: 'Nothing after from:' })
    expect(f.items.value).toEqual([])
    expect(f.rows.value.length).toBe(3)
    await f.go({ fq: '' })
    expect(f.error.value).toBeNull()
    expect(f.items.value).toHaveLength(2)
  })

  it('says a network failure, and recovers on the next try', async () => {
    let down = true
    const { client } = server({
      files: () => {
        if (down) throw new TypeError('offline')
        return undefined
      },
    })
    const f = useFiles(client)
    await f.init(blankState())
    expect(f.error.value?.slug).toBe('network')
    down = false
    await f.loadFiles()
    expect(f.error.value).toBeNull()
    expect(f.items.value).toHaveLength(2)
  })

  it('drops the answer of a question that is no longer the latest', async () => {
    const waiters: (() => void)[] = []
    const { client } = server({
      files: (q) => {
        if (q.get('q') === 'slow') {
          return new Promise<Response>((resolve) => waiters.push(() => resolve(json({ root: 'label', path: [], recursive: true, items: [file('s')], total: 1, pending: 0 })))) as never
        }
        return undefined
      },
    })
    const f = useFiles(client)
    await f.init(blankState())
    const slow = f.go({ fq: 'slow' })
    await Promise.resolve()
    await f.go({ fq: 'fast' })
    waiters.forEach((w) => w())
    await slow
    expect(f.items.value.map((i) => i.filename)).toEqual(['a.pdf', 'b.pdf'])
  })
})

describe('the open file', () => {
  it('opens a file, and keeps it when the list changes under it', async () => {
    const { client } = server()
    const f = useFiles(client)
    await f.init(blankState())
    f.openFile(f.items.value[1]!)
    expect(f.state.value.file).toBe(sha('b'))
    expect(f.open.value?.filename).toBe('b.pdf')
    await f.go({ fq: 'nothing' }) // the directory's files are the same here, but the open one stays whatever the list says
    expect(f.open.value?.filename).toBe('b.pdf')
    f.openFile(null)
    expect(f.open.value).toBeNull()
  })

  it('finds a file from the address on a later page', async () => {
    const pages: Record<string, FileEntry[]> = { '': [file('a'), file('b')], p2: [file('c', 3)], p3: [file('d', 4)] }
    const { client, calls } = server({
      files: (q) => {
        const cur = q.get('cursor') ?? ''
        const next = cur === '' ? 'p2' : cur === 'p2' ? 'p3' : undefined
        return json({ root: 'label', path: [], recursive: true, items: pages[cur], total: 4, pending: 0, ...(next ? { next_cursor: next } : {}) })
      },
    })
    const f = useFiles(client)
    await f.init({ ...blankState(), file: sha('d') })
    expect(f.open.value?.filename).toBe('d.pdf')
    expect(f.openMissing.value).toBe(false)
    expect(calls.filter((c) => c.startsWith('GET /files?')).length).toBe(3)
  })

  it('says so when the file of the address is nowhere in the directory', async () => {
    const { client } = server()
    const f = useFiles(client)
    await f.init({ ...blankState(), file: sha('z') })
    expect(f.open.value).toBeNull()
    expect(f.openMissing.value).toBe(true)
  })

  it('lists every message that carried a file', async () => {
    const { client } = server()
    const f = useFiles(client)
    await f.openCarriers(sha('a'))
    expect(f.carriersOf.value).toBe(sha('a'))
    expect(f.carriers.value).toHaveLength(2)
    f.closeCarriers()
    expect(f.carriers.value).toEqual([])
  })
})

describe('choosing, and what the bulk actions act on', () => {
  async function ready(state = blankState()) {
    const { client } = server()
    const f = useFiles(client)
    await f.init(state)
    return f
  }

  it('is the messages of the files that are chosen, by id, once each', async () => {
    const f = await ready({ ...blankState(), path: ['Clients'] })
    f.choose(sha('a'))
    f.choose(sha('b'), { shift: true })
    const b = f.bulk.value
    expect(b).toMatchObject({ ok: true, selection: { ids: [1, 2] }, what: '2 files chosen', approximate: false })
    expect(b.ok && b.label).toBe('the 2 messages that carried the 2 files you chose')
    f.choose(sha('a'))
    expect(f.bulk.value).toMatchObject({ selection: { ids: [1] }, label: 'the message that carried the file you chose' })
    f.clearChosen()
    expect(f.chosenItems.value).toEqual([])
  })

  it('is the open directory as a search, with the scope, when no file is chosen', async () => {
    const f = await ready({ ...blankState(), path: ['Clients', 'Acme'], fq: 'ext:pdf' })
    const b = f.bulk.value
    expect(b).toMatchObject({ ok: true, selection: { query: '(ext:pdf) tag:"Clients/Acme/*" has:attachment' }, approximate: false })
    expect(b.ok && b.what).toBe('all 1 file of Clients / Acme and below')
  })

  it('is the whole directory without a scope', async () => {
    const f = await ready({ ...blankState(), path: ['(no label)'] })
    expect(f.bulk.value).toMatchObject({ ok: true, selection: { query: '-has:tag has:attachment' } })
  })

  it('is offered at the top of a root only with a scope', async () => {
    const f = await ready()
    expect(f.bulk.value).toMatchObject({ ok: false })
    await f.go({ fq: 'attachment:invoice' })
    expect(f.bulk.value).toMatchObject({ ok: true, selection: { query: '(attachment:invoice) has:attachment' } })
  })

  it('is not offered for a directory with no search of its own, and says why', async () => {
    const { client } = server({ dirs: (path) => (path.join('/') === '' ? json({ root: 'folder', path: [], dirs: [dir(['any'], 3, { query: '', query_exact: false })] }) : undefined) })
    const f = useFiles(client)
    await f.init({ ...blankState(), root: 'folder', path: ['any'] })
    const b = f.bulk.value
    expect(b.ok).toBe(false)
    expect(!b.ok && b.reason).toMatch(/cannot be written as a search/)
  })

  it('knows a directory that only approximates its messages', async () => {
    const { client } = server({ dirs: () => json({ root: 'type', path: [], dirs: [dir(['pdf'], 3, { query: 'has:pdf', query_exact: false })] }) })
    const f = useFiles(client)
    await f.init({ ...blankState(), root: 'type', path: ['pdf'] })
    expect(f.bulk.value).toMatchObject({ ok: true, approximate: true, selection: { query: 'has:pdf has:attachment' } })
  })

  it('forgets a choice when the directory changes', async () => {
    const f = await ready({ ...blankState(), path: ['Clients'] })
    f.choose(sha('a'))
    await f.go({ path: ['Personal'] })
    expect(f.chosenItems.value).toEqual([])
  })
})
