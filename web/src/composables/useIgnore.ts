import { ref } from 'vue'
import { api as defaultApi, type createApi } from '@/api/client'
import type { components } from '@/api/schema'
import { problemOf, type Problem } from '@/api/problems'

type Api = ReturnType<typeof createApi>
export type IgnoreRule = components['schemas']['IgnoreRule']
export type RulePreview = components['schemas']['PreviewOutputBody']

/**
 * Ignore (docs/spec/06 §8) from the screen: the rules, the preview a rule is shown in before it applies, and the
 * hiding and showing of single messages. Each call either returns what the server said or leaves a problem to show.
 */
export function useIgnore(client: Api = defaultApi) {
  const rules = ref<IgnoreRule[]>([])
  const error = ref<Problem | null>(null)

  /** Runs one request. A success with no body (204) answers `true`; a failure leaves its problem in `error`. */
  async function run<T>(fn: () => Promise<{ data?: T; error?: unknown; response: Response }>): Promise<T | true | null> {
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

  async function loadRules(): Promise<void> {
    const res = await run<{ rules: IgnoreRule[] }>(() => client.GET('/ignore/rules'))
    if (res && res !== true) rules.value = res.rules
  }

  /** What the rule would hide. Nothing changes. */
  async function preview(query: string): Promise<RulePreview | null> {
    const res = await run<RulePreview>(() => client.POST('/ignore/rules/preview', { body: { query } }))
    return res === true ? null : res
  }

  /** Makes the rule apply. Call it only after the person has seen the preview. */
  async function createRule(query: string, name = ''): Promise<IgnoreRule | null> {
    const made = await run<IgnoreRule>(() => client.POST('/ignore/rules', { body: { query, name } }))
    await loadRules()
    return made === true ? null : made
  }

  async function deleteRule(id: number): Promise<{ hidden_before: number; hidden_after: number } | null> {
    const res = await run<{ hidden_before: number; hidden_after: number }>(() => client.DELETE('/ignore/rules/{id}', { params: { path: { id } } }))
    await loadRules()
    return res === true ? null : res
  }

  /** Hides one message. `id` is the message id the list and the search give. */
  async function ignoreMessage(id: string): Promise<boolean> {
    return (await run(() => client.PUT('/ignore/messages/{id}', { params: { path: { id } } }))) !== null
  }

  /** Shows a message again. Resolves to whether a rule still matches it, so that it stays shown as an exception. */
  async function restoreMessage(id: string): Promise<{ exception: boolean } | null> {
    const res = await run<{ exception: boolean }>(() => client.DELETE('/ignore/messages/{id}', { params: { path: { id } } }))
    return res === null || res === true ? null : res
  }

  function clearError(): void {
    error.value = null
  }

  return { rules, error, loadRules, preview, createRule, deleteRule, ignoreMessage, restoreMessage, clearError }
}
