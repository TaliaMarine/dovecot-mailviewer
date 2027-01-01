import { ref } from 'vue'
import { api as defaultApi, type createApi } from '@/api/client'
import type { components } from '@/api/schema'
import { problemOf, type Problem } from '@/api/problems'
import { quoteValue } from '@/search/terms'
import type { Selection } from '@/composables/useTags'

type Api = ReturnType<typeof createApi>
export type Case = components['schemas']['Case']
export type CaseTimeline = components['schemas']['CaseTimeline']
export type CaseBatch = components['schemas']['BulkBatch']
export type CaseKind = 'case.add' | 'case.remove'

/** The search that lists the messages of a case. */
export const caseQuery = (name: string): string => `case:${quoteValue(name)}`

/**
 * The person's cases (docs/spec/06 §4): collections of messages for a matter, kept in the app. Messages go in and out with the
 * same staged bulk actions as tags, so there is a preview first and an exact undo. The mail server is never involved.
 */
export function useCases(client: Api = defaultApi) {
  const cases = ref<Case[]>([])
  const error = ref<Problem | null>(null)
  const staged = ref<CaseBatch | null>(null)
  const staging = ref(false)
  const timeline = ref<CaseTimeline | null>(null)
  const timelineLoading = ref(false)
  let ticket = 0

  async function call<T>(fn: () => Promise<{ data?: T; error?: unknown; response: Response }>): Promise<T | true | null> {
    error.value = null
    try {
      const res = await fn()
      if (!res.error && res.response.ok) return res.data ?? true
      error.value = problemOf(res.error, res.response)
      return null
    } catch {
      error.value = { slug: 'network', status: 0, detail: '' }
      return null
    }
  }

  async function load(): Promise<void> {
    const res = await call<{ cases: Case[] }>(() => client.GET('/cases'))
    if (res && res !== true) cases.value = res.cases
  }

  async function create(name: string, description = ''): Promise<Case | null> {
    const made = await call<Case>(() => client.POST('/cases', { body: { name, description } }))
    if (made && made !== true) {
      await load()
      return made
    }
    return null
  }

  async function update(id: number, change: { name?: string; description?: string; status?: 'open' | 'closed' }): Promise<Case | null> {
    const made = await call<Case>(() => client.PATCH('/cases/{id}', { params: { path: { id } }, body: change }))
    if (made && made !== true) {
      await load()
      return made
    }
    return null
  }

  async function remove(id: number): Promise<boolean> {
    const ok = await call(() => client.DELETE('/cases/{id}', { params: { path: { id } } }))
    await load()
    return ok !== null
  }

  /** Stages putting a selection in a case, or taking it out. A staging that is no longer the latest is dropped. */
  async function stage(selection: Selection, kind: CaseKind, name: string): Promise<CaseBatch | null> {
    const t = ++ticket
    staging.value = true
    const res = await call<CaseBatch>(() => client.POST('/bulk', { body: { selection, action: { kind, case: name } } }))
    if (t !== ticket) return null
    staging.value = false
    staged.value = res && res !== true ? res : null
    return staged.value
  }

  async function apply(id: number): Promise<CaseBatch | null> {
    const res = await call<CaseBatch>(() => client.POST('/bulk/{id}/apply', { params: { path: { id } } }))
    if (res && res !== true) {
      await load()
      return res
    }
    return null
  }

  async function undo(id: number): Promise<CaseBatch | null> {
    const res = await call<CaseBatch>(() => client.POST('/bulk/{id}/undo', { params: { path: { id } } }))
    if (res && res !== true) {
      await load()
      return res
    }
    return null
  }

  async function loadTimeline(id: number, gapDays = 14): Promise<void> {
    timelineLoading.value = true
    const res = await call<CaseTimeline>(() => client.GET('/cases/{id}/timeline', { params: { path: { id }, query: { gap_days: gapDays } } }))
    timelineLoading.value = false
    timeline.value = res && res !== true ? res : null
  }

  /** Writes the note on one message of a case ("" takes it away), and reads the timeline again. */
  async function setNote(caseId: number, messageId: number, note: string): Promise<boolean> {
    const ok = await call(() => client.PUT('/cases/{id}/items/{message}/note', { params: { path: { id: caseId, message: messageId } }, body: { note } }))
    if (ok !== null) await loadTimeline(caseId)
    return ok !== null
  }

  function discard() {
    ticket++
    staging.value = false
    staged.value = null
    error.value = null
  }

  return { cases, error, staged, staging, timeline, timelineLoading, load, create, update, remove, stage, apply, undo, loadTimeline, setNote, discard }
}
