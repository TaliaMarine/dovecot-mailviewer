<script setup lang="ts">
import StatusPage from './StatusPage.vue'
import { useSessionStore } from '@/stores/session'

const session = useSessionStore()
</script>

<template>
  <StatusPage title="Too many sign-in attempts">
    <p>Sign-in was tried many times in a short while from this address. Wait a minute, then try again.</p>
    <template #actions>
      <button type="button" class="primary" @click="session.signIn('/')">Try again</button>
    </template>
  </StatusPage>
</template>
