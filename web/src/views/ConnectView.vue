<script setup lang="ts">
// Connect (or reconnect) the Dovecot mailbox (02 §3). The login and password are checked against the mail server
// over TLS first, and only then stored, encrypted. The password never comes back from the server.
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import StatusPage from './StatusPage.vue'
import { api } from '@/api/client'
import { describe, problemOf } from '@/api/problems'
import { useSessionStore } from '@/stores/session'

const route = useRoute()
const router = useRouter()
const session = useSessionStore()

const login = ref(session.me?.email ?? '')
const password = ref('')
const busy = ref(false)
const error = ref('')
const loginLocked = ref(false)
const failed = computed(() => route.query.reason === 'failed')

onMounted(async () => {
  // A mailbox that is already connected keeps its login: only the password can change (one login per account).
  try {
    const { data } = await api.GET('/connection')
    if (data?.login) {
      login.value = data.login
      loginLocked.value = true
    }
  } catch {
    // The form still works without it.
  }
})

async function submit() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    const { data, error: err, response } = await api.POST('/connection', { body: { login: login.value.trim(), password: password.value } })
    if (!data) {
      error.value = describe(problemOf(err, response))
      return
    }
    password.value = '' // do not leave it in the page
    await session.load(true)
    const back = typeof route.query.return === 'string' && route.query.return.startsWith('/') && !route.query.return.startsWith('//') ? route.query.return : '/m'
    await router.replace(back)
  } catch {
    error.value = describe({ slug: 'network', status: 0, detail: '' })
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <StatusPage :title="failed ? 'Enter your mailbox password again' : 'Connect your mailbox'">
    <p v-if="failed" class="notice" role="status">The mail server no longer accepts the saved password. Nothing has been retried since, so your mailbox is not locked.</p>
    <p v-else>Franking reads your mail from your Dovecot mailbox. Enter the login and password you use for that mailbox.</p>
    <form id="connect" novalidate @submit.prevent="submit">
      <label for="login">Mailbox login</label>
      <input id="login" v-model="login" name="login" type="text" autocomplete="username" inputmode="email" spellcheck="false" :readonly="loginLocked" required />
      <label for="password">Mailbox password</label>
      <input id="password" v-model="password" name="password" type="password" autocomplete="current-password" required />
      <p v-if="error" class="error" role="alert">{{ error }}</p>
      <p class="fine">The password is checked with the mail server over an encrypted connection, then stored encrypted. Franking only reads your mail. It never changes, moves or deletes anything, and it never marks a message as read on the server.</p>
    </form>
    <template #actions>
      <button type="submit" form="connect" class="primary" :disabled="busy || !login || !password">{{ busy ? 'Checking…' : 'Connect mailbox' }}</button>
    </template>
  </StatusPage>
</template>

<style scoped>
form {
  display: flex;
  flex-direction: column;
  gap: 6px;
  margin-top: 12px;
}
label {
  font-weight: 600;
  font-size: 13px;
  margin-top: 6px;
}
input {
  box-sizing: border-box;
  width: 100%;
  height: 38px;
  padding: 0 10px;
  font: inherit;
  color: var(--frk-ink);
  background: var(--frk-paper);
  border: 1px solid color-mix(in srgb, var(--frk-ink) 40%, transparent);
  border-radius: var(--frk-radius-control);
}
input:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 1px;
}
input[readonly] {
  background: var(--frk-frame);
}
.error {
  margin: 8px 0 0;
  padding: 8px 10px;
  color: var(--frk-franked);
  border: 1px solid var(--frk-franked);
  border-radius: var(--frk-radius-control);
}
.notice {
  color: var(--frk-pending);
}
.fine {
  margin: 12px 0 0;
  font-size: 13px;
  color: var(--frk-ink-muted);
}
button:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
</style>
