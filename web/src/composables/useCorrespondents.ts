import { ref } from 'vue'
import { api as defaultApi, type createApi } from '@/api/client'
import type { components } from '@/api/schema'
import { problemOf, type Problem } from '@/api/problems'

type Api = ReturnType<typeof createApi>
export type Correspondent = components['schemas']['Correspondent']
export type CorrespondentCard = components['schemas']['CorrespondentCard']
export type Organisation = components['schemas']['Organisation']
export type PeopleSort = 'volume' | 'recent' | 'name'
export type PeopleTab = 'people' | 'organisations'

/** The search that lists what somebody wrote to you. */
export const fromQuery = (address: string): string => `from:${address}`
/** The search that lists what you wrote to somebody. */
export const toQuery = (address: string): string => `to:${address}`
/** The search that lists everything an organisation wrote. */
export const orgQuery = (domain: string): string => `from:@${domain}`

/** A reply time in seconds, in the words a person uses: "3 hours", "2 days". Under a minute is "under a minute". */
export function replyTime(secs: number | undefined | null): string {
  if (secs === undefined || secs === null || !Number.isFinite(secs)) return 'not known'
  const unit = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`
  if (secs < 60) return 'under a minute'
  if (secs < 3600) return unit(Math.round(secs / 60), 'minute')
  if (secs < 86400) return unit(Math.round(secs / 3600), 'hour')
  return unit(Math.round(secs / 86400), 'day')
}

/** The bars of the monthly sparkline: each month's height in pixels for mail received and mail sent, from the counts. */
export function monthBars(months: readonly { received: number; sent: number }[], max: number): { received: number; sent: number }[] {
  const peak = Math.max(0, ...months.flatMap((m) => [m.received, m.sent]))
  const h = (n: number) => (n === 0 || peak === 0 ? 0 : Math.max(2, Math.round((n / peak) * max)))
  return months.map((m) => ({ received: h(m.received), sent: h(m.sent) }))
}

/**
 * The people of the mail (docs/spec/06 §5): a list with a search and an order, one person's card, and the VIP mark.
 * The server derives everything from the mail that is shown, so an ignored message never counts.
 */
export function useCorrespondents(client: Api = defaultApi) {
  const tab = ref<PeopleTab>('people')
  const people = ref<Correspondent[]>([])
  const orgs = ref<Organisation[]>([])
  const total = ref(0)
  const next = ref('')
  const loading = ref(false)
  const error = ref<Problem | null>(null)
  const search = ref('')
  const sort = ref<PeopleSort>('volume')
  const vipOnly = ref(false)
  /** Only the people at this domain, when an organisation was chosen. */
  const org = ref('')
  const card = ref<CorrespondentCard | null>(null)
  const cardLoading = ref(false)
  const cardError = ref<Problem | null>(null)
  let ticket = 0
  let cardTicket = 0

  const query = () => ({ search: search.value.trim() || undefined, sort: sort.value, vip: vipOnly.value || undefined, limit: 50 })
  const peopleQuery = () => ({ ...query(), org: org.value || undefined })

  /** Reads the first page of the list again. A search that is no longer the latest is dropped. */
  async function load(): Promise<void> {
    const t = ++ticket
    loading.value = true
    error.value = null
    try {
      if (tab.value === 'people') {
        const res = await client.GET('/correspondents', { params: { query: peopleQuery() } })
        if (t !== ticket) return
        if (res.error || !res.response.ok) throw problemOf(res.error, res.response)
        people.value = res.data!.correspondents
        total.value = res.data!.total
        next.value = res.data!.next_cursor ?? ''
      } else {
        const res = await client.GET('/organisations', { params: { query: query() } })
        if (t !== ticket) return
        if (res.error || !res.response.ok) throw problemOf(res.error, res.response)
        orgs.value = res.data!.organisations
        total.value = res.data!.total
        next.value = res.data!.next_cursor ?? ''
      }
    } catch (e) {
      if (t !== ticket) return
      error.value = isProblem(e) ? e : { slug: 'network', status: 0, detail: '' }
    } finally {
      if (t === ticket) loading.value = false
    }
  }

  /** Adds the next page to the list. */
  async function more(): Promise<void> {
    if (!next.value || loading.value) return
    const t = ++ticket
    loading.value = true
    try {
      if (tab.value === 'people') {
        const res = await client.GET('/correspondents', { params: { query: { ...peopleQuery(), cursor: next.value } } })
        if (t !== ticket) return
        if (res.error || !res.response.ok) throw problemOf(res.error, res.response)
        people.value = [...people.value, ...res.data!.correspondents]
        next.value = res.data!.next_cursor ?? ''
      } else {
        const res = await client.GET('/organisations', { params: { query: { ...query(), cursor: next.value } } })
        if (t !== ticket) return
        if (res.error || !res.response.ok) throw problemOf(res.error, res.response)
        orgs.value = [...orgs.value, ...res.data!.organisations]
        next.value = res.data!.next_cursor ?? ''
      }
    } catch (e) {
      if (t !== ticket) return
      error.value = isProblem(e) ? e : { slug: 'network', status: 0, detail: '' }
    } finally {
      if (t === ticket) loading.value = false
    }
  }

  /** Opens the card of an address. The card that arrives last for a different address than the one asked for is dropped. */
  async function open(address: string): Promise<void> {
    const t = ++cardTicket
    cardLoading.value = true
    cardError.value = null
    try {
      const res = await client.GET('/correspondents/{address}', { params: { path: { address } } })
      if (t !== cardTicket) return
      if (res.error || !res.response.ok) {
        cardError.value = problemOf(res.error, res.response)
        card.value = null
        return
      }
      card.value = res.data!
    } catch {
      if (t === cardTicket) cardError.value = { slug: 'network', status: 0, detail: '' }
    } finally {
      if (t === cardTicket) cardLoading.value = false
    }
  }

  function closeCard() {
    cardTicket++
    card.value = null
    cardError.value = null
    cardLoading.value = false
  }

  /** Marks or unmarks an address as a VIP, in the card and in the list, at once; the mark is put back if the server refuses. */
  async function setVip(address: string, vip: boolean): Promise<boolean> {
    const was = card.value?.vip
    const apply = (v: boolean) => {
      if (card.value?.address === address) card.value = { ...card.value, vip: v }
      people.value = people.value.map((p) => (p.address === address ? { ...p, vip: v } : p))
    }
    apply(vip)
    try {
      const res = vip
        ? await client.PUT('/correspondents/{address}/vip', { params: { path: { address } } })
        : await client.DELETE('/correspondents/{address}/vip', { params: { path: { address } } })
      if (res.error || !res.response.ok) throw problemOf(res.error, res.response)
      if (vipOnly.value && !vip) people.value = people.value.filter((p) => p.address !== address)
      return true
    } catch (e) {
      apply(was ?? !vip)
      error.value = isProblem(e) ? e : { slug: 'network', status: 0, detail: '' }
      return false
    }
  }

  return { tab, people, orgs, total, next, loading, error, search, sort, vipOnly, org, card, cardLoading, cardError, load, more, open, closeCard, setVip }
}

function isProblem(e: unknown): e is Problem {
  return typeof e === 'object' && e !== null && 'slug' in e && 'status' in e
}
