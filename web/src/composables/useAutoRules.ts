import { ref } from 'vue'
import { api as defaultApi, type createApi } from '@/api/client'
import type { components } from '@/api/schema'
import { problemOf, type Problem } from '@/api/problems'

type Api = ReturnType<typeof createApi>
export type AutoRule = components['schemas']['AutoRule']
export type RuleAction = components['schemas']['RuleActionBody']
export type RuleBatch = components['schemas']['BulkBatch']

/**
 * The person's rules (docs/spec/06 §3): when new mail matches a query, add a tag or put it in a case. A rule applies to mail
 * that arrives after it was made; what it would do to the mail that is here already is staged first, with a preview.
 */
export function useAutoRules(client: Api = defaultApi) {
  const rules = ref<AutoRule[]>([])
  const error = ref<Problem | null>(null)
  /** The batches a backfill staged, one for each action, or empty. */
  const backfill = ref<RuleBatch[]>([])
  const busy = ref(false)

  async function call<T>(fn: () => Promise<{ data?: T; error?: unknown; response: Response }>): Promise<T | true | null> {
    error.value = null
    busy.value = true
    try {
      const res = await fn()
      if (!res.error && res.response.ok) return res.data ?? true
      error.value = problemOf(res.error, res.response)
      return null
    } catch {
      error.value = { slug: 'network', status: 0, detail: '' }
      return null
    } finally {
      busy.value = false
    }
  }

  async function load(): Promise<void> {
    const res = await call<{ rules: AutoRule[] }>(() => client.GET('/rules'))
    if (res && res !== true) rules.value = res.rules
  }

  async function create(name: string, query: string, actions: RuleAction[]): Promise<AutoRule | null> {
    const made = await call<AutoRule>(() => client.POST('/rules', { body: { name, query, actions } }))
    if (made && made !== true) {
      await load()
      return made
    }
    return null
  }

  async function update(id: number, change: { name?: string; query?: string; enabled?: boolean; actions?: RuleAction[] }): Promise<AutoRule | null> {
    const made = await call<AutoRule>(() => client.PATCH('/rules/{id}', { params: { path: { id } }, body: change }))
    if (made && made !== true) {
      await load()
      return made
    }
    return null
  }

  async function remove(id: number): Promise<boolean> {
    const ok = await call(() => client.DELETE('/rules/{id}', { params: { path: { id } } }))
    await load()
    return ok !== null
  }

  /** Stages what the rule would do to the mail that is here already. */
  async function stageBackfill(id: number): Promise<RuleBatch[]> {
    const res = await call<{ batches: RuleBatch[] }>(() => client.POST('/rules/{id}/backfill', { params: { path: { id } } }))
    backfill.value = res && res !== true ? res.batches : []
    return backfill.value
  }

  async function applyBatch(id: number): Promise<RuleBatch | null> {
    const res = await call<RuleBatch>(() => client.POST('/bulk/{id}/apply', { params: { path: { id } } }))
    if (res && res !== true) {
      backfill.value = backfill.value.map((b) => (b.id === id ? res : b))
      return res
    }
    return null
  }

  async function undoBatch(id: number): Promise<RuleBatch | null> {
    const res = await call<RuleBatch>(() => client.POST('/bulk/{id}/undo', { params: { path: { id } } }))
    if (res && res !== true) {
      backfill.value = backfill.value.map((b) => (b.id === id ? res : b))
      return res
    }
    return null
  }

  function discard() {
    backfill.value = []
    error.value = null
  }

  return { rules, error, backfill, busy, load, create, update, remove, stageBackfill, applyBatch, undoBatch, discard }
}
