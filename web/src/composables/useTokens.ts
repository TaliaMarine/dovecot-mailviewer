import { ref } from 'vue'
import { api as defaultApi, type createApi } from '@/api/client'
import type { components } from '@/api/schema'
import { problemOf, type Problem } from '@/api/problems'

type Api = ReturnType<typeof createApi>
export type Token = components['schemas']['Token']
export type TokenCreated = components['schemas']['TokenCreated']
export type TokenOptions = components['schemas']['TokenOptions']
export type TokenScope = components['schemas']['TokenScope']
export type TokenRestrictions = components['schemas']['TokenRestrictions']
export type TokenActivity = components['schemas']['TokenActivity']
export type NewToken = components['schemas']['TokenCreateInputBody']
export type TokenChange = { name?: string; scopes?: string[]; restrictions?: TokenRestrictions }

/**
 * The person's access tokens for MCP clients (docs/spec/10 §3). The secret of a token is in the answer to making it, or to
 * rotating it, and nowhere else: it goes to the caller and is not kept here.
 */
export function useTokens(client: Api = defaultApi) {
  const tokens = ref<Token[]>([])
  const options = ref<TokenOptions | null>(null)
  const error = ref<Problem | null>(null)
  const busy = ref(false)
  const activity = ref<TokenActivity[]>([])
  const activityLoading = ref(false)
  let activityTicket = 0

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

  /** Reads the tokens, and what the form for a new one offers, again. A failure keeps what is shown and says so in `error`. */
  async function load(): Promise<void> {
    const res = await call<{ tokens: Token[]; options: TokenOptions }>(() => client.GET('/tokens'))
    if (res && res !== true) {
      tokens.value = res.tokens
      options.value = res.options
    }
  }

  /** Makes a token. The answer holds its secret, which is never shown again. */
  async function create(input: NewToken): Promise<TokenCreated | null> {
    const made = await call<TokenCreated>(() => client.POST('/tokens', { body: input }))
    if (made && made !== true) {
      await refresh()
      return made
    }
    return null
  }

  async function update(id: number, change: TokenChange): Promise<Token | null> {
    const made = await call<Token>(() => client.PATCH('/tokens/{id}', { params: { path: { id } }, body: change }))
    if (made && made !== true) {
      await refresh()
      return made
    }
    return null
  }

  /** Gives a token a new secret. The old one stops working at once. */
  async function rotate(id: number): Promise<TokenCreated | null> {
    const made = await call<TokenCreated>(() => client.POST('/tokens/{id}/rotate', { params: { path: { id } } }))
    if (made && made !== true) {
      await refresh()
      return made
    }
    return null
  }

  async function revoke(id: number): Promise<boolean> {
    const ok = await call(() => client.DELETE('/tokens/{id}', { params: { path: { id } } }))
    if (ok === null) return false
    await refresh()
    return true
  }

  /** Revokes every token. Answers how many it revoked, or null. */
  async function revokeAll(): Promise<number | null> {
    const res = await call<{ revoked: number }>(() => client.POST('/tokens/revoke-all'))
    if (res && res !== true) {
      await refresh()
      return res.revoked
    }
    return null
  }

  /** The last calls a token made, newest first. A later request wins over an earlier one that is still out. */
  async function loadActivity(id: number, limit = 100): Promise<void> {
    const t = ++activityTicket
    activityLoading.value = true
    activity.value = []
    const res = await call<{ calls: TokenActivity[] }>(() => client.GET('/tokens/{id}/activity', { params: { path: { id }, query: { limit } } }))
    if (t !== activityTicket) return
    activityLoading.value = false
    if (res && res !== true) activity.value = res.calls
  }

  /** Reads the list again after a change, without losing a problem the change itself reported. */
  async function refresh(): Promise<void> {
    const res = await client.GET('/tokens').catch(() => null)
    if (res?.data) {
      tokens.value = res.data.tokens
      options.value = res.data.options
    }
  }

  function clearError() {
    error.value = null
  }

  return { tokens, options, error, busy, activity, activityLoading, load, create, update, rotate, revoke, revokeAll, loadActivity, clearError }
}
