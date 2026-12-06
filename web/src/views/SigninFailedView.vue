<script setup lang="ts">
import StatusPage from './StatusPage.vue'
import { useSessionStore } from '@/stores/session'

const session = useSessionStore()
</script>

<template>
  <StatusPage title="Sign-in did not complete">
    <p>Something went wrong while signing you in, and nothing was changed. It is usually fixed by trying again.</p>
    <p>If it keeps happening, tell your administrator. They can see the reason in the server log.</p>
    <template #actions>
      <button type="button" class="primary" @click="session.signIn('/')">Sign in again</button>
    </template>
  </StatusPage>
</template>
