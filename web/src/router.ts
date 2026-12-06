import { createRouter, createWebHistory } from 'vue-router'
import { useSessionStore } from '@/stores/session'

// The prototype's generated sample mail (VITE_DEMO=1), or the user's own mailbox read live.
const DEMO = import.meta.env.VITE_DEMO === '1'

// View state (query, selection, drill path) moves into the URL as the real routes land (12 §9).
export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', redirect: '/m' },
    { path: '/m/:lens?', name: 'mail', component: () => (DEMO ? import('./views/MainView.vue') : import('./views/LiveMailView.vue')) },
    { path: '/connect', name: 'connect', component: () => import('./views/ConnectView.vue'), meta: { noMailbox: true } },
    { path: '/denied', name: 'denied', component: () => import('./views/DeniedView.vue'), meta: { public: true } },
    { path: '/signin-failed', name: 'signin-failed', component: () => import('./views/SigninFailedView.vue'), meta: { public: true } },
    { path: '/slow-down', name: 'slow-down', component: () => import('./views/SlowDownView.vue'), meta: { public: true } },
    { path: '/unreachable', name: 'unreachable', component: () => import('./views/UnreachableView.vue'), meta: { public: true } },
  ],
})

// Every route needs a session unless it says otherwise: a new page is protected by default, as on the server.
router.beforeEach(async (to) => {
  if (to.meta.public) return true
  const session = useSessionStore()
  await session.load()
  if (session.status === 'anonymous') {
    session.signIn(to.fullPath) // leaves the SPA: the IdP page is not ours
    return false
  }
  if (session.status === 'unreachable') return { name: 'unreachable' }
  // Signed in, but no mailbox yet: the first thing to do is connect it (02 §3).
  if (!DEMO && !to.meta.noMailbox && session.me && !session.me.mailbox_connected) return { name: 'connect', query: { return: to.fullPath } }
  return true
})
