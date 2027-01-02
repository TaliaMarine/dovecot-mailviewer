<script setup lang="ts">
import { computed } from 'vue'
import { mdiKeyOutline, mdiLogout } from '@mdi/js'
import { useSessionStore } from '@/stores/session'

const emit = defineEmits<{ connections: [] }>()
const session = useSessionStore()
const label = computed(() => session.me?.name || session.me?.email || 'Account')
const initials = computed(() =>
  label.value
    .split(/[\s@.]+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((p) => p[0]!.toUpperCase())
    .join(''),
)
</script>

<template>
  <v-menu v-if="session.me" location="bottom end">
    <template #activator="{ props }">
      <button v-bind="props" type="button" class="avatar" :aria-label="`Account menu for ${label}`">{{ initials }}</button>
    </template>
    <div class="panel">
      <div class="who">
        <strong>{{ label }}</strong>
        <span v-if="session.me.email && session.me.email !== label" class="mail">{{ session.me.email }}</span>
        <span class="role" :class="{ admin: session.isAdmin }">{{ session.isAdmin ? 'Administrator' : 'User' }}</span>
      </div>
      <button v-if="session.me.features.mcp" type="button" class="item" @click="emit('connections')">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiKeyOutline" /></svg>
        Connections
      </button>
      <button type="button" class="item" @click="session.signOut()">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiLogout" /></svg>
        Sign out
      </button>
    </div>
  </v-menu>
</template>

<style scoped>
.avatar {
  all: unset;
  box-sizing: border-box;
  display: grid;
  place-items: center;
  width: 32px;
  height: 32px;
  margin-left: 6px;
  border-radius: 50%;
  cursor: pointer;
  font-size: 12px;
  font-weight: 700;
  background: var(--frk-select);
  color: var(--frk-registered);
  border: 1px solid var(--frk-hairline);
}
.avatar:hover {
  background: color-mix(in srgb, var(--frk-registered) 20%, transparent);
}
.avatar:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.panel {
  min-width: 240px;
  padding: 6px;
  background: var(--frk-paper);
  color: var(--frk-ink);
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-float);
  box-shadow: 0 6px 20px color-mix(in srgb, var(--frk-registered) 16%, transparent);
}
.who {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 8px 10px 10px;
  border-bottom: 1px solid var(--frk-hairline);
  margin-bottom: 4px;
}
.mail {
  color: var(--frk-ink-muted);
  font-size: 13px;
}
.role {
  margin-top: 4px;
  width: fit-content;
  padding: 0 8px;
  border-radius: var(--frk-radius-control);
  font-size: 12px;
  background: var(--frk-frame);
}
.role.admin {
  background: var(--frk-select);
  color: var(--frk-registered);
}
.item {
  all: unset;
  box-sizing: border-box;
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  padding: 8px 10px;
  border-radius: var(--frk-radius-control);
  cursor: pointer;
}
.item:hover {
  background: var(--frk-hover);
}
.item:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: -2px;
}
svg {
  width: 18px;
  height: 18px;
  fill: currentColor;
}
</style>
