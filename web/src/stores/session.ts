import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { api, setCsrfToken, setUnauthorizedHandler } from '@/api/client'
import type { components } from '@/api/schema'

export type Me = components['schemas']['Me']

// With VITE_DEMO=1 the app runs on generated sample data without a server. The end-to-end tests of the
// prototype use it, so they need neither a backend nor a login.
const DEMO = import.meta.env.VITE_DEMO === '1'

const DEMO_ME: Me = {
  id: 'usr_demo',
  name: 'Alice Example',
  email: 'alice@franking.test',
  role: 'user',
  mailbox_connected: false,
  csrf_token: 'demo',
  session_expires_at: '2099-01-01T00:00:00Z',
  features: { ai: false, mcp: false },
}

export type SessionStatus = 'idle' | 'loading' | 'signed-in' | 'anonymous' | 'unreachable'

/** Who is signed in. The browser only ever holds an opaque cookie: no tokens live here (02 §1). */
export const useSessionStore = defineStore('session', () => {
  const me = ref<Me | null>(null)
  const status = ref<SessionStatus>('idle')
  let inflight: Promise<void> | null = null

  const isAdmin = computed(() => me.value?.role === 'admin')

  async function load(force = false): Promise<void> {
    if (!force && (status.value === 'signed-in' || status.value === 'anonymous')) return
    inflight ??= doLoad().finally(() => (inflight = null))
    return inflight
  }

  async function doLoad(): Promise<void> {
    if (DEMO) {
      me.value = DEMO_ME
      status.value = 'signed-in'
      return
    }
    status.value = 'loading'
    try {
      const { data, response } = await api.GET('/me')
      if (response.status === 401) {
        me.value = null
        status.value = 'anonymous'
      } else if (data) {
        me.value = data
        setCsrfToken(data.csrf_token)
        status.value = 'signed-in'
      } else {
        status.value = 'unreachable'
      }
    } catch {
      status.value = 'unreachable'
    }
  }

  /** Sends the browser through the IdP and back to `returnTo`. */
  function signIn(returnTo: string = location.pathname + location.search): void {
    location.assign(`/auth/login?return=${encodeURIComponent(returnTo)}`)
  }

  /** Ends the session here, then at the IdP when it offers a logout URL. */
  async function signOut(): Promise<void> {
    let target = '/'
    if (!DEMO) {
      try {
        const res = await fetch('/auth/logout', {
          method: 'POST',
          credentials: 'same-origin',
          headers: me.value ? { 'X-CSRF-Token': me.value.csrf_token } : {},
        })
        const body = (await res.json()) as { end_session_url?: string }
        if (body.end_session_url) target = body.end_session_url
      } catch {
        // The server may be down. Leave anyway: the cookie expires on its own.
      }
    }
    me.value = null
    status.value = 'anonymous'
    setCsrfToken('')
    location.assign(target)
  }

  // A request that finds the session gone (idle timeout, removed from the group, logged out elsewhere)
  // sends the person to sign in again instead of showing a pile of failed requests.
  setUnauthorizedHandler(() => {
    if (status.value !== 'signed-in') return
    me.value = null
    status.value = 'anonymous'
    signIn()
  })

  return { me, status, isAdmin, load, signIn, signOut }
})
