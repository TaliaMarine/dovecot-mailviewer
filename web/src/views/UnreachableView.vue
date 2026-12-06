<script setup lang="ts">
import StatusPage from './StatusPage.vue'
import { useRouter } from 'vue-router'
import { useSessionStore } from '@/stores/session'

const session = useSessionStore()
const router = useRouter()

async function retry() {
  await session.load(true)
  if (session.status === 'signed-in') await router.replace('/')
  else if (session.status === 'anonymous') session.signIn('/')
}
</script>

<template>
  <StatusPage title="Can't reach the server">
    <p>The page could not get an answer from the server. Your mail is safe, nothing was lost.</p>
    <template #actions>
      <button type="button" class="primary" @click="retry">Retry now</button>
    </template>
  </StatusPage>
</template>
