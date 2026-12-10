import { computed, ref, shallowRef } from 'vue'
import { api as defaultApi, type createApi } from '@/api/client'
import type { components } from '@/api/schema'
import { problemOf, type Problem } from '@/api/problems'
import { chooseMonth, toggleField, removeFields } from '@/search/terms'
import type { LiveRow } from './useLiveMail'

type Api = ReturnType<typeof createApi>
export type SearchHit = components['schemas']['SearchHit']
export type Facets = components['schemas']['FacetsOutputBody']
export type HistogramBucket = components['schemas']['HistogramBucket']
export type QueryChip = components['schemas']['QueryChip']

/** How many hits a search returns at most. The facets say how many there are in all. */
export const HIT_LIMIT = 200

/** Why a hit is hidden, in words (the Ignored view only). Empty when it is shown. */
export function hiddenReason(h: Pick<SearchHit, 'ignored_by_hand' | 'ignored_by'>): string {
  const why = [...(h.ignored_by_hand ? ['by hand'] : []), ...(h.ignored_by ?? []).map((r) => `rule ${r}`)]
  return why.join(', ')
}

/** One search hit as a row of the message list. */
/** What the rows of the results are. */
export type SearchGroup = 'messages' | 'thread' | 'sender'

export function hitRow(h: SearchHit): LiveRow {
  const from = h.from
  const hiddenBy = hiddenReason(h)
  return {
    id: h.message_id,
    fromName: from.name || from.address || '(unknown sender)',
    subject: h.subject || '(no subject)',
    snippet: h.snippet,
    ...(h.group_count > 1 ? { groupCount: h.group_count } : {}),
    ...(h.tags?.length ? { tags: h.tags } : {}),
    ...(h.has_note ? { hasNote: true } : {}),
    contentId: h.id,
    ...(h.subject_parts?.length ? { subjectParts: h.subject_parts } : {}),
    ...(h.snippet_parts?.length ? { snippetParts: h.snippet_parts } : {}),
    date: Date.parse(h.sent_at ?? '') || Date.parse(h.received_at) || 0,
    hasAttachments: h.has_attachments,
    seen: h.read,
    flagged: h.flagged,
    answered: h.answered,
    ...(hiddenBy ? { hiddenBy } : {}),
    ...(h.thread_id ? { threadId: h.thread_id } : {}),
  }
}

/**
 * The search state of the mail screen: the text in the box, the query that was last run, its hits, facet counts and
 * timeline. A response that is no longer for the latest query is dropped, so a slow answer can never replace a newer
 * one. The query text is the only state: every facet and the timeline edit it, then run again.
 */
export function useSearch(client: Api = defaultApi) {
  /** The text in the box, as typed. */
  const text = ref('')
  /** The query that was last run. Empty means no search: the folder view is showing. */
  const query = ref('')
  const active = computed(() => query.value.trim() !== '')
  /** What a row of the results is: a message, a conversation or a sender. */
  const group = ref<SearchGroup>('messages')
  const hits = shallowRef<LiveRow[]>([])
  const total = ref(0)
  const facets = ref<Facets | null>(null)
  const buckets = ref<HistogramBucket[]>([])
  /** The clauses of the query that was run, each of which can be removed, negated or edited. */
  const chips = ref<QueryChip[]>([])
  const loading = ref(false)
  /** The server's reason the query was refused, or what went wrong. */
  const error = ref<Problem | null>(null)
  /** Some folder is not fully indexed yet, so results may be missing mail. */
  const indexing = ref(false)

  let token = 0

  function clearResults() {
    hits.value = []
    total.value = 0
    facets.value = null
    buckets.value = []
    chips.value = []
  }

  async function run(q: string): Promise<void> {
    const next = q.trim()
    text.value = q
    query.value = next
    error.value = null
    const t = ++token
    if (!next) {
      loading.value = false
      clearResults()
      return
    }
    loading.value = true
    let res: [Awaited<ReturnType<Api['GET']>>, Awaited<ReturnType<Api['GET']>>, Awaited<ReturnType<Api['GET']>>]
    try {
      res = await Promise.all([
        client.GET('/search', { params: { query: { q: next, limit: HIT_LIMIT, ...(group.value === 'messages' ? {} : { group: group.value }) } } }),
        client.GET('/search/facets', { params: { query: { q: next } } }),
        client.GET('/search/histogram', { params: { query: { q: next } } }),
      ])
      // The chips are a convenience: a search is not held up by them, and one that cannot be parsed fails on its own.
      void client
        .GET('/search/parse', { params: { query: { q: next } } })
        .then((r) => {
          if (t === token) chips.value = r.data?.chips ?? []
        })
        .catch(() => {
          if (t === token) chips.value = []
        })
    } catch {
      if (t !== token) return
      loading.value = false
      clearResults()
      error.value = { slug: 'network', status: 0, detail: '' }
      return
    }
    if (t !== token) return
    loading.value = false
    const failed = res.find((r) => !r.data)
    if (failed) {
      clearResults()
      error.value = problemOf(failed.error, failed.response)
      return
    }
    const [s, f, h] = res as [{ data: components['schemas']['SearchOutputBody'] }, { data: Facets }, { data: { buckets: HistogramBucket[] } }]
    hits.value = s.data.hits.map(hitRow)
    total.value = f.data.total
    facets.value = f.data
    buckets.value = h.data.buckets
  }

  /** Asks the server whether the index is still being built. It never fails the search: the notice just stays off. */
  async function refreshIndexing(): Promise<void> {
    try {
      const res = await client.GET('/sync')
      if (res.data) indexing.value = res.data.indexing
    } catch {
      indexing.value = false
    }
  }

  /** Shows the results as messages, conversations or senders, and runs the search again to get them. */
  function setGroup(g: SearchGroup): Promise<void> {
    group.value = g
    return query.value ? run(query.value) : Promise.resolve()
  }

  /** Runs what the box says, or stops searching when it is empty. */
  function submit(): Promise<void> {
    return run(text.value)
  }

  function clear(): Promise<void> {
    return run('')
  }

  /** Adds or takes out a folder term (in:). The facet's own term is the one left out when its count is made. */
  function toggleFolder(name: string): Promise<void> {
    return run(toggleField(query.value, 'in', name))
  }

  /** Adds or takes out "has:attachment". */
  function toggleAttachments(): Promise<void> {
    return run(toggleField(query.value, 'has', 'attachment'))
  }

  /** Chooses a month on the timeline (date:yyyy-mm), or takes it out when it is already chosen. */
  function chooseTimelineMonth(month: string): Promise<void> {
    return run(chooseMonth(query.value, month))
  }

  /** Takes the folder and attachment terms out of the query, to see everything the rest of it matches. */
  function resetFacets(): Promise<void> {
    return run(removeFields(query.value, ['in', 'has']))
  }

  return {
    text, query, active, group, setGroup, chips, hits, total, facets, buckets, loading, error, indexing,
    run, submit, clear, toggleFolder, toggleAttachments, chooseTimelineMonth, resetFacets, refreshIndexing,
  }
}
