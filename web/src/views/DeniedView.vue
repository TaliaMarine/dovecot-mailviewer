<script setup lang="ts">
import StatusPage from './StatusPage.vue'
import { useSessionStore } from '@/stores/session'

const session = useSessionStore()
</script>

<template>
  <StatusPage title="Your account isn't allowed to use this app">
    <p>You signed in, but your account is not in a group that may use Franking.</p>
    <p>Ask your administrator to add you to <strong>mail-users</strong>. Once they have, sign in again.</p>
    <template #actions>
      <button type="button" class="primary" @click="session.signIn('/')">Try again</button>
      <button type="button" @click="session.signOut()">Use a different account</button>
    </template>
  </StatusPage>
</template>
