import { ref } from 'vue'
import { api as defaultApi, type createApi } from '@/api/client'
import type { components } from '@/api/schema'
import { problemOf, type Problem } from '@/api/problems'

type Api = ReturnType<typeof createApi>
export type Lens = components['schemas']['Lens']
export type LensTemplate = components['schemas']['LensTemplate']

/** The least that can be drawn of a sparkline: the height in pixels of each week's bar, from the counts. */
export function sparkHeights(weeks: readonly number[], max: number): number[] {
  const peak = Math.max(0, ...weeks)
  if (peak === 0) return weeks.map(() => 0)
  // A week with mail always shows: at least a hairline above the baseline, so that "some" and "none" differ.
  return weeks.map((n) => (n === 0 ? 0 : Math.max(2, Math.round((n / peak) * max))))
}

/**
 * The lenses of the sidebar (docs/spec/05 §6): saved queries with a live count, what is new, and 12 weeks of arrivals.
 * The server counts, through the same planner as a search, so ignored mail is never in a count.
 */
export function useLenses(client: Api = defaultApi) {
  const lenses = ref<Lens[]>([])
  const templates = ref<LensTemplate[]>([])
  const error = ref<Problem | null>(null)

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

  /** Reads the lenses again, with their counts. A failure keeps what is shown and says so in `error`. */
  async function load(): Promise<void> {
    const res = await call<{ lenses: Lens[] }>(() => client.GET('/lenses'))
    if (res && res !== true) lenses.value = res.lenses
  }

  async function loadTemplates(): Promise<void> {
    const res = await call<{ templates: LensTemplate[] }>(() => client.GET('/lenses/templates'))
    if (res && res !== true) templates.value = res.templates
  }

  /** Saves a query as a lens. Resolves to the lens, or null with the reason in `error`. */
  async function create(name: string, query: string): Promise<Lens | null> {
    const made = await call<Lens>(() => client.POST('/lenses', { body: { name, query } }))
    if (made && made !== true) {
      await load()
      return made
    }
    return null
  }

  async function remove(id: number): Promise<boolean> {
    const ok = (await call(() => client.DELETE('/lenses/{id}', { params: { path: { id } } }))) !== null
    // Reading the list again clears the error; the reason the delete failed is kept.
    const problem = error.value
    await load()
    if (problem) error.value = problem
    return ok
  }

  /** Notes that the lens has been looked at, so that what is new is counted from now. */
  async function viewed(id: number): Promise<void> {
    const res = await call<Lens>(() => client.POST('/lenses/{id}/viewed', { params: { path: { id } } }))
    if (res && res !== true) lenses.value = lenses.value.map((l) => (l.id === id ? res : l))
  }

  function clearError(): void {
    error.value = null
  }

  return { lenses, templates, error, load, loadTemplates, create, remove, viewed, clearError }
}
