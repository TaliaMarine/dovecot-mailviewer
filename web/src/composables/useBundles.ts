import { ref } from 'vue'
import { api as defaultApi, type createApi } from '@/api/client'
import type { components } from '@/api/schema'
import { problemOf, type Problem } from '@/api/problems'

type Api = ReturnType<typeof createApi>
export type BundleEntry = components['schemas']['BundleEntry']
export type MessageBundle = components['schemas']['MessageBundle']
export type BundleOverrideResult = components['schemas']['BundleOverrideResult']

/** The search that lists the messages of a bundle. */
export const bundleQuery = (name: string): string => `bundle:${name}`

/** Below this the rules are unsure of a message's bundle (docs/spec/06 §2): the reader says so. */
export const UNSURE = 0.8

/** A message's confidence as a whole percentage, never 0 or 100 for a result that is not certain. */
export function percent(confidence: number): number {
  const p = Math.round(confidence * 100)
  return confidence < 1 ? Math.min(99, Math.max(1, p)) : 100
}

/** What a correction did, in words. */
export function overrideNote(r: BundleOverrideResult, label: string): string {
  const n = r.changed.toLocaleString('en')
  const msgs = r.changed === 1 ? 'message' : 'messages'
  return r.changed === 0 ? `Mail from ${r.sender} is in ${label}. No message changed.` : `Mail from ${r.sender} is in ${label}. ${n} ${msgs} changed.`
}

/**
 * The bundles of the sidebar, with how many messages each holds (docs/spec/06 §2). The counts are the server's and leave
 * out hidden mail. Nothing here touches the mail server.
 */
export function useBundles(client: Api = defaultApi) {
  const bundles = ref<BundleEntry[]>([])
  /** Messages whose text is read and that the scorer has not sorted yet. */
  const pending = ref(0)
  const error = ref<Problem | null>(null)

  /** Reads the list again. A failure keeps what is shown and says so in `error`. */
  async function load(): Promise<void> {
    try {
      const res = await client.GET('/bundles', { params: { query: {} } })
      if (res.data) {
        bundles.value = res.data.bundles
        pending.value = res.data.pending
        error.value = null
      } else {
        error.value = problemOf(res.error, res.response)
      }
    } catch {
      error.value = { slug: 'network', status: 0, detail: '' }
    }
  }

  return { bundles, pending, error, load }
}

/**
 * The bundle of the open message, and the correction for its sender ("This is Human"). A message with no bundle yet, or one
 * the index does not have, has none: that answer is "no bundle", not an error.
 */
export function useMessageBundle(client: Api = defaultApi) {
  const bundle = ref<MessageBundle | null>(null)
  const loading = ref(false)
  const error = ref<Problem | null>(null)
  /** What the last correction did, in words. */
  const note = ref('')
  let ticket = 0

  /** Reads the bundle of a message. An answer for a message that is no longer the open one is dropped. */
  async function load(messageId: string | null): Promise<void> {
    const t = ++ticket
    bundle.value = null
    error.value = null
    note.value = ''
    if (!messageId) return
    loading.value = true
    try {
      const res = await client.GET('/messages/{id}/bundle', { params: { path: { id: messageId } } })
      if (t !== ticket) return
      if (res.data) bundle.value = res.data
      else if (res.response.status !== 404) error.value = problemOf(res.error, res.response)
    } catch {
      if (t === ticket) error.value = { slug: 'network', status: 0, detail: '' }
    } finally {
      if (t === ticket) loading.value = false
    }
  }

  /** Puts all mail from a sender in a bundle. Resolves to what it did, or null with the reason in `error`. */
  async function set(sender: string, name: string): Promise<BundleOverrideResult | null> {
    error.value = null
    try {
      const res = await client.PUT('/bundles/overrides/{sender}', { params: { path: { sender } }, body: { bundle: name as MessageBundle['bundle'] } })
      if (res.data) return res.data
      error.value = problemOf(res.error, res.response)
    } catch {
      error.value = { slug: 'network', status: 0, detail: '' }
    }
    return null
  }

  /** Takes the correction for a sender away. */
  async function clear(sender: string): Promise<BundleOverrideResult | null> {
    error.value = null
    try {
      const res = await client.DELETE('/bundles/overrides/{sender}', { params: { path: { sender } } })
      if (res.data) return res.data
      error.value = problemOf(res.error, res.response)
    } catch {
      error.value = { slug: 'network', status: 0, detail: '' }
    }
    return null
  }

  return { bundle, loading, error, note, load, set, clear }
}

/** The theme hue each bundle's dot has, by slot, so that a bundle keeps its colour in both themes. */
export const BUNDLE_HUES: Record<string, string> = {
  human: 'hue-1', newsletters: 'hue-2', receipts: 'hue-3', notifications: 'hue-8', outreach: 'hue-7', security: 'hue-4', calendar: 'hue-6', personal: 'hue-5',
}
