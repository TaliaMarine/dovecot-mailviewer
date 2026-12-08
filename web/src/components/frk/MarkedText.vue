<script setup lang="ts">
// Text with the words that were searched for marked. The parts come from the server as text, never as markup.
import type { TextPart } from './listrow'

defineProps<{ text: string; parts?: readonly TextPart[] }>()
</script>

<template>
  <template v-if="parts?.length"
    ><template v-for="(p, i) in parts" :key="i"
      ><mark v-if="p.match" class="hit">{{ p.text }}</mark
      ><template v-else>{{ p.text }}</template></template
    ></template
  ><template v-else>{{ text }}</template>
</template>

<style scoped>
.hit {
  background: color-mix(in srgb, var(--frk-registered) 20%, transparent);
  color: var(--frk-ink);
  font-weight: 600;
  border-radius: 2px;
}
</style>
