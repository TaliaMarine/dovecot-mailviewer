import { ref } from 'vue'
import { api as defaultApi, type createApi } from '@/api/client'
import type { components } from '@/api/schema'
import { problemOf, type Problem } from '@/api/problems'

type Api = ReturnType<typeof createApi>
export type ShelfItem = components['schemas']['ShelfItem']
export type ShelfMessage = components['schemas']['ShelfMessage']
export type ShelfFacet = components['schemas']['ShelfFacet']
export type ShelfKind = ShelfItem['kind']
export type ShelfSort = 'recent' | 'size' | 'copies'
export type ShelfView = 'table' | 'gallery'
/** The filters of the shelf's facets. An empty one filters nothing. */
export interface ShelfFilter {
  kind: string
  ext: string
  size: string
  sender: string
  year: number | null
}

export const KIND_LABELS: Record<string, string> = {
  image: 'Images', pdf: 'PDFs', document: 'Documents', spreadsheet: 'Spreadsheets', presentation: 'Presentations', archive: 'Archives', media: 'Audio and video', other: 'Other',
}
export const SIZE_LABELS: Record<string, string> = { tiny: 'Under 100 KB', small: '100 KB to 1 MB', medium: '1 to 10 MB', large: 'Over 10 MB' }

/** The largest picture that the gallery draws. Each one is read from the mail server when it is shown, so big ones are left as tiles. */
export const MAX_THUMBNAIL = 2 * 1024 * 1024

/** The address that downloads one attachment of one message (the reader's own endpoint). */
export const downloadHref = (m: Pick<ShelfMessage, 'message_id' | 'attachment_index'>): string | null =>
  m.message_id ? `/api/v1/messages/${encodeURIComponent(m.message_id)}/attachments/${m.attachment_index}` : null

/** Whether the gallery may draw this file: a picture of a kind that cannot run, small enough. SVG and PDF are never drawn. */
export const canThumbnail = (it: Pick<ShelfItem, 'previewable' | 'size_bytes' | 'latest'>): boolean =>
  it.previewable && it.size_bytes <= MAX_THUMBNAIL && downloadHref(it.latest) !== null

/** A size in the units a person reads: "12 KB", "3.4 MB". */
export function sizeText(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`
  const mb = bytes / (1024 * 1024)
  return `${mb < 10 ? mb.toFixed(1) : Math.round(mb)} MB`
}

/** "7 times in 4 conversations", the way the shelf says how often a file was sent. */
export function sentText(copies: number, threads: number): string {
  const times = copies === 1 ? 'once' : `${copies} times`
  return threads <= 1 ? (copies === 1 ? 'sent once' : `sent ${times} in one conversation`) : `sent ${times} in ${threads} conversations`
}

/**
 * The attachment shelf (docs/spec/06 §7): every file of the messages a query selects, each listed once however often it was sent,
 * with facets. The server scopes it through the search planner, so files of ignored mail are never on it.
 */
export function useShelf(client: Api = defaultApi) {
  const items = ref<ShelfItem[]>([])
  const total = ref(0)
  const pending = ref(0)
  const next = ref('')
  const facets = ref<{ kinds: ShelfFacet[]; exts: ShelfFacet[]; sizes: ShelfFacet[]; senders: ShelfFacet[]; years: ShelfFacet[] }>({ kinds: [], exts: [], sizes: [], senders: [], years: [] })
  const loading = ref(false)
  const error = ref<Problem | null>(null)
  const query = ref('')
  const name = ref('')
  const sort = ref<ShelfSort>('recent')
  const filter = ref<ShelfFilter>({ kind: '', ext: '', size: '', sender: '', year: null })
  const view = ref<ShelfView>('table')
  /** The messages that carried the file that is open, and its name. */
  const carriers = ref<ShelfMessage[]>([])
  const carriersOf = ref<ShelfItem | null>(null)
  const carriersError = ref<Problem | null>(null)
  let ticket = 0
  let carrierTicket = 0

  const params = (cursor?: string) => ({
    q: query.value.trim() || undefined,
    name: name.value.trim() || undefined,
    kind: (filter.value.kind || undefined) as ShelfKind | undefined,
    ext: filter.value.ext || undefined,
    size: (filter.value.size || undefined) as 'tiny' | 'small' | 'medium' | 'large' | undefined,
    sender: filter.value.sender || undefined,
    year: filter.value.year ?? undefined,
    sort: sort.value,
    limit: view.value === 'gallery' ? 48 : 50,
    cursor,
  })

  async function fetchPage(cursor?: string) {
    const t = ++ticket
    loading.value = true
    error.value = null
    try {
      const res = await client.GET('/attachments', { params: { query: params(cursor) } })
      if (t !== ticket) return
      if (res.error || !res.response.ok) {
        error.value = problemOf(res.error, res.response)
        return
      }
      const d = res.data!
      items.value = cursor ? [...items.value, ...d.items] : d.items
      total.value = d.total
      pending.value = d.pending
      next.value = d.next_cursor ?? ''
      facets.value = d.facets
    } catch {
      if (t === ticket) error.value = { slug: 'network', status: 0, detail: '' }
    } finally {
      if (t === ticket) loading.value = false
    }
  }

  /** Reads the first page again with the current query, filters and order. A reply that is no longer the latest is dropped. */
  const load = () => fetchPage()
  /** Adds the next page. */
  async function more(): Promise<void> {
    if (next.value && !loading.value) await fetchPage(next.value)
  }

  /** Sets or clears one facet: choosing the value that is already chosen clears it. */
  async function toggle<K extends keyof ShelfFilter>(key: K, value: ShelfFilter[K]): Promise<void> {
    filter.value = { ...filter.value, [key]: filter.value[key] === value ? (key === 'year' ? null : '') : value }
    await load()
  }

  async function clearFilters(): Promise<void> {
    filter.value = { kind: '', ext: '', size: '', sender: '', year: null }
    name.value = ''
    await load()
  }

  const filtered = () => Object.values(filter.value).some((v) => v !== '' && v !== null) || name.value.trim() !== ''

  /** Opens the list of every message that carried a file. */
  async function openCarriers(it: ShelfItem): Promise<void> {
    const t = ++carrierTicket
    carriersOf.value = it
    carriers.value = []
    carriersError.value = null
    try {
      const res = await client.GET('/attachments/{sha}/messages', { params: { path: { sha: it.sha256 }, query: { limit: 200 } } })
      if (t !== carrierTicket) return
      if (res.error || !res.response.ok) {
        carriersError.value = problemOf(res.error, res.response)
        return
      }
      carriers.value = res.data!.messages
    } catch {
      if (t === carrierTicket) carriersError.value = { slug: 'network', status: 0, detail: '' }
    }
  }

  function closeCarriers() {
    carrierTicket++
    carriersOf.value = null
    carriers.value = []
    carriersError.value = null
  }

  return { items, total, pending, next, facets, loading, error, query, name, sort, filter, view, carriers, carriersOf, carriersError, load, more, toggle, clearFilters, filtered, openCarriers, closeCarriers }
}
