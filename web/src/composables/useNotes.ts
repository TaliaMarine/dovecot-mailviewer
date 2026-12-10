import { ref } from 'vue'
import { api as defaultApi, type createApi } from '@/api/client'
import type { components } from '@/api/schema'
import { problemOf, type Problem } from '@/api/problems'

type Api = ReturnType<typeof createApi>
export type Note = components['schemas']['Note']

/**
 * The private note on the open message (docs/spec/06 §1). A note stays in the app. A message that is not in the index yet
 * cannot have one: that answer is "no note", not an error.
 */
export function useNotes(client: Api = defaultApi) {
  const note = ref<Note | null>(null)
  const loading = ref(false)
  const error = ref<Problem | null>(null)
  let ticket = 0

  /** Reads the note of a message. An answer for a message that is no longer the open one is dropped. */
  async function load(messageId: string | null): Promise<void> {
    const t = ++ticket
    note.value = null
    error.value = null
    if (!messageId) return
    loading.value = true
    try {
      const res = await client.GET('/messages/{id}/note', { params: { path: { id: messageId } } })
      if (t !== ticket) return
      if (res.data) note.value = res.data
      else if (res.response.status !== 404) error.value = problemOf(res.error, res.response)
    } catch {
      if (t === ticket) error.value = { slug: 'network', status: 0, detail: '' }
    } finally {
      if (t === ticket) loading.value = false
    }
  }

  /** Saves the note. Resolves to true, or false with the reason in `error`. */
  async function save(messageId: string, text: string): Promise<boolean> {
    error.value = null
    try {
      const res = await client.PUT('/messages/{id}/note', { params: { path: { id: messageId } }, body: { text } })
      if (res.data) {
        note.value = res.data
        return true
      }
      error.value = problemOf(res.error, res.response)
    } catch {
      error.value = { slug: 'network', status: 0, detail: '' }
    }
    return false
  }

  async function remove(messageId: string): Promise<boolean> {
    error.value = null
    try {
      const res = await client.DELETE('/messages/{id}/note', { params: { path: { id: messageId } } })
      if (res.response.ok) {
        note.value = null
        return true
      }
      error.value = problemOf(res.error, res.response)
    } catch {
      error.value = { slug: 'network', status: 0, detail: '' }
    }
    return false
  }

  return { note, loading, error, load, save, remove }
}
