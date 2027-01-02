// Small stand-ins for the file browser's server, for the tests of its components.
import { vi } from 'vitest'
import { createApi } from '@/api/client'
import type { FileDir, FileEntry } from './state'

export const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
export const sha = (c: string) => c.repeat(64)
export const dir = (path: string[], files = 1, extra: Partial<FileDir> = {}): FileDir =>
  ({ name: path[path.length - 1]!, path, files, messages: files, has_children: false, query: `tag:"${path.join('/')}/*"`, query_exact: true, ...extra })
export const file = (c: string, extra: Partial<FileEntry> = {}, id = 1): FileEntry =>
  ({
    sha256: sha(c), filename: `${c}.pdf`, other_names: [], mime: 'application/pdf', kind: 'pdf', ext: 'pdf', size_bytes: 2048, copies: 3, threads: 2,
    first_at: '2025-03-01T10:00:00Z', last_at: '2025-03-14T14:02:00Z', labels: ['Clients/Acme'], preview: 'pdf',
    latest: { id, message_id: `msg_${id}`, attachment_index: 0, filename: `${c}.pdf`, subject: 'Re: Ghent renovation', from: { name: 'Jan Peeters', address: 'jan@acme.be' }, received_at: '2025-03-14T14:02:00Z', mailbox: 'INBOX', thread_id: 7 },
    paths: [{ root: 'label', path: ['Clients', 'Acme'] }, { root: 'folder', path: ['INBOX'] }],
    ...extra,
  }) as FileEntry

export const TREE: Record<string, FileDir[]> = {
  '': [dir(['Clients'], 9, { has_children: true }), dir(['Personal'], 2), dir(['(no label)'], 4, { pseudo: true, query: '-has:tag' })],
  Clients: [dir(['Clients', 'Acme'], 6, { has_children: true }), dir(['Clients', 'Globex'], 0)],
  'Clients/Acme': [dir(['Clients', 'Acme', 'Invoices'], 5)],
}

export function stub(opts: { items?: FileEntry[]; tree?: Record<string, FileDir[]>; total?: number; pending?: number } = {}) {
  const calls: string[] = []
  const items = opts.items ?? [file('a', {}, 1), file('b', { filename: 'scan.png', kind: 'image', mime: 'image/png', labels: [] }, 2)]
  const tree = opts.tree ?? TREE
  const fetchImpl = vi.fn(async (req: Request) => {
    const url = new URL(req.url)
    const p = url.pathname.replace('/api/v1', '')
    calls.push(`${req.method} ${p}${url.search}`)
    if (p === '/files/dirs') return json({ root: 'label', path: [], dirs: tree[url.searchParams.getAll('path').join('/')] ?? [] })
    if (p === '/files') return json({ root: 'label', path: [], recursive: false, items, total: opts.total ?? items.length, pending: opts.pending ?? 0 })
    if (p === '/search/parse') return json({ chips: [] })
    if (p.endsWith('/messages')) return json({ messages: [] })
    return json({ detail: 'no route' }, 404)
  })
  return { client: createApi(fetchImpl as unknown as typeof fetch), calls }
}
