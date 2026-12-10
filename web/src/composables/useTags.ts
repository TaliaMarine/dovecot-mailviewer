import { ref } from 'vue'
import { api as defaultApi, type createApi } from '@/api/client'
import type { components } from '@/api/schema'
import { problemOf, type Problem } from '@/api/problems'
import { quoteValue } from '@/search/terms'

type Api = ReturnType<typeof createApi>
export type Tag = components['schemas']['Tag']
export type Batch = components['schemas']['BulkBatch']
export type Selection = components['schemas']['BulkSelection']
export type BulkKind = 'tag.add' | 'tag.remove'

/** An action on more messages than this needs the count to be read and confirmed (docs/spec/12 §7). */
export const CONFIRM_OVER = 1000

/** The search that lists the messages with a tag. */
export const tagQuery = (name: string): string => `tag:${quoteValue(name)}`

/**
 * The person's tags and the bulk actions that apply them (docs/spec/06, 12 §7). An action is staged first, with a preview;
 * applying it says how far the selection drifted; an applied one can be undone. The mail server is never involved.
 */
export function useTags(client: Api = defaultApi) {
  const tags = ref<Tag[]>([])
  const error = ref<Problem | null>(null)
  /** The batch that is staged for the dialog's choice, or null. */
  const staged = ref<Batch | null>(null)
  const staging = ref(false)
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

  /** Reads the tags again, with their counts. A failure keeps what is shown and says so in `error`. */
  async function load(): Promise<void> {
    const res = await call<{ tags: Tag[] }>(() => client.GET('/tags'))
    if (res && res !== true) tags.value = res.tags
  }

  /** Makes a tag. Resolves to it, or null with the reason in `error`. */
  async function create(name: string): Promise<Tag | null> {
    const made = await call<Tag>(() => client.POST('/tags', { body: { name } }))
    if (made && made !== true) {
      await load()
      return made
    }
    return null
  }

  /** Stages an action on a selection. A staging that is no longer the latest is dropped. */
  async function stage(selection: Selection, kind: BulkKind, tag: string): Promise<Batch | null> {
    const t = ++ticket
    staging.value = true
    const res = await call<Batch>(() => client.POST('/bulk', { body: { selection, action: { kind, tag } } }))
    if (t !== ticket) return null
    staging.value = false
    staged.value = res && res !== true ? res : null
    return staged.value
  }

  async function apply(id: number): Promise<Batch | null> {
    const res = await call<Batch>(() => client.POST('/bulk/{id}/apply', { params: { path: { id } } }))
    if (res && res !== true) {
      await load()
      return res
    }
    return null
  }

  async function undo(id: number): Promise<Batch | null> {
    const res = await call<Batch>(() => client.POST('/bulk/{id}/undo', { params: { path: { id } } }))
    if (res && res !== true) {
      await load()
      return res
    }
    return null
  }

  /** Forgets what was staged (the dialog closed). */
  function discard() {
    ticket++
    staging.value = false
    staged.value = null
    error.value = null
  }

  function clearError() {
    error.value = null
  }

  return { tags, error, staged, staging, load, create, stage, apply, undo, discard, clearError }
}
