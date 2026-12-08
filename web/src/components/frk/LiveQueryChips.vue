<script setup lang="ts">
// The clauses of the query that was run, as chips (docs/spec/05 §7). Each can be edited (it is selected in the box),
// excluded or included again, or removed. The server cuts the query and writes the edited texts.
import { mdiClose, mdiMinusCircleOutline, mdiPlusCircleOutline } from '@mdi/js'
import type { QueryChip } from '@/composables/useSearch'

defineProps<{ chips: readonly QueryChip[] }>()
const emit = defineEmits<{ run: [query: string]; edit: [chip: QueryChip] }>()
</script>

<template>
  <ul v-if="chips.length" class="chips" aria-label="Search terms">
    <li v-for="c in chips" :key="`${c.from}:${c.text}`" class="chip" :class="{ neg: c.negated }">
      <button type="button" class="body" :title="`Edit ${c.text}`" @click="emit('edit', c)">
        <span class="sr-only">Edit </span>{{ c.text }}
      </button>
      <button
        v-if="c.flipped"
        type="button"
        class="act"
        :aria-label="c.negated ? `Include ${c.text} again` : `Leave out ${c.text}`"
        :title="c.negated ? 'Include again' : 'Leave out'"
        @click="emit('run', c.flipped)"
      >
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="c.negated ? mdiPlusCircleOutline : mdiMinusCircleOutline" /></svg>
      </button>
      <button type="button" class="act" :aria-label="`Remove ${c.text}`" title="Remove" @click="emit('run', c.without)">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiClose" /></svg>
      </button>
    </li>
  </ul>
</template>

<style scoped>
.chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin: 0;
  padding: 6px 12px 0;
  list-style: none;
}
.chip {
  display: inline-flex;
  align-items: center;
  max-width: 100%;
  border: 1px solid var(--frk-hairline);
  border-radius: 14px;
  background: var(--frk-paper);
  font-size: 13px;
}
.chip.neg {
  border-color: var(--frk-franked);
}
.chip.neg .body {
  text-decoration: line-through;
  text-decoration-thickness: 1px;
}
.body,
.act {
  all: unset;
  box-sizing: border-box;
  cursor: pointer;
  color: var(--frk-ink);
}
.body {
  min-height: 24px;
  max-width: 280px;
  padding: 0 4px 0 10px;
  line-height: 24px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.act {
  display: grid;
  place-items: center;
  width: 24px;
  height: 24px;
  border-radius: 12px;
  color: var(--frk-ink-muted);
}
.body:hover,
.act:hover {
  background: var(--frk-hover);
  color: var(--frk-ink);
}
.body:focus-visible,
.act:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 1px;
}
.act svg {
  width: 16px;
  height: 16px;
  fill: currentColor;
}
.sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip: rect(0 0 0 0);
  white-space: nowrap;
}
</style>
