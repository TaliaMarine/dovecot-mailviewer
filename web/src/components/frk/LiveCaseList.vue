<script setup lang="ts">
// The person's cases in the sidebar (docs/spec/06 §4), each with how many messages it holds. Choosing one searches for it; the
// timeline button lays it out in time.
import { caseQuery, type Case } from '@/composables/useCases'

defineProps<{ cases: readonly Case[]; query: string }>()
const emit = defineEmits<{ open: [c: Case]; timeline: [c: Case]; manage: [] }>()
const fmt = (n: number) => n.toLocaleString('en')
const same = (a: string, b: string) => a.trim() === b.trim()
</script>

<template>
  <nav v-if="cases.length" class="cases" aria-label="Cases">
    <div class="head">
      <h2>Cases</h2>
      <button type="button" class="manage" @click="emit('manage')">Manage</button>
    </div>
    <ul>
      <li v-for="c in cases" :key="c.id" :class="{ closed: c.status === 'closed' }">
        <button type="button" class="open" :aria-current="same(caseQuery(c.name), query) ? 'true' : undefined" :title="`Search for ${caseQuery(c.name)}`" @click="emit('open', c)">
          <span class="name">{{ c.name }}</span>
          <span v-if="c.status === 'closed'" class="state">closed</span>
          <span class="n tnum">{{ fmt(c.count) }}</span>
        </button>
        <button type="button" class="tl" :aria-label="`Timeline of ${c.name}`" title="Timeline" @click="emit('timeline', c)">⌛</button>
      </li>
    </ul>
  </nav>
</template>

<style scoped>
.cases {
  padding: 4px 8px 0;
}
.head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  margin: 12px 8px 4px;
}
h2 {
  margin: 0;
  font-size: 12px;
  font-weight: 600;
  color: var(--frk-ink-muted);
}
.manage {
  all: unset;
  cursor: pointer;
  font-size: 12px;
  color: var(--frk-registered);
  text-decoration: underline;
  padding: 2px 4px;
}
.manage:focus-visible,
.tl:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 1px;
}
ul {
  list-style: none;
  margin: 0;
  padding: 0;
}
li {
  display: flex;
  align-items: center;
}
.open {
  all: unset;
  box-sizing: border-box;
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 28px;
  padding: 0 8px;
  border-radius: var(--frk-radius-control);
  cursor: pointer;
}
.open:hover {
  background: var(--frk-hover);
}
.open[aria-current='true'] {
  background: var(--frk-select);
  font-weight: 600;
}
.open:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: -2px;
}
.closed .name {
  color: var(--frk-ink-muted);
}
.name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.state {
  font-size: 11px;
  color: var(--frk-ink-muted);
}
.n {
  flex: none;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.tl {
  all: unset;
  flex: none;
  cursor: pointer;
  padding: 2px 6px;
  font-size: 13px;
  color: var(--frk-ink-muted);
  border-radius: var(--frk-radius-control);
}
.tl:hover {
  background: var(--frk-hover);
}
</style>
