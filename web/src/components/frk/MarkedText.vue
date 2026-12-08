<script setup lang="ts">
// Text with the words that were searched for marked. The parts come from the server as text, never as markup.
import type { TextPart } from './listrow'

defineProps<{ text: string; parts?: readonly TextPart[] }>()
</script>

<template>
  <span v-if="parts?.length">
    <component :is="p.match ? 'mark' : 'span'" v-for="(p, i) in parts" :key="i" :class="{ hit: p.match }">{{ p.text }}</component>
  </span>
  <span v-else>{{ text }}</span>
</template>

<style scoped>
.hit {
  background: color-mix(in srgb, var(--frk-registered) 20%, transparent);
  color: var(--frk-ink);
  font-weight: 600;
  border-radius: 2px;
}
</style>
