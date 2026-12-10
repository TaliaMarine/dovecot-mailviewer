<script setup lang="ts">
// The person's tags in the sidebar (docs/spec/06 §1), each with how many messages carry it. Choosing one searches for it.
import { tagQuery, type Tag } from '@/composables/useTags'

defineProps<{ tags: readonly Tag[]; query: string }>()
const emit = defineEmits<{ open: [tag: Tag] }>()
const fmt = (n: number) => n.toLocaleString('en')
const same = (a: string, b: string) => a.trim() === b.trim()
</script>

<template>
  <nav v-if="tags.length" class="tags" aria-label="Tags">
    <h2>Tags</h2>
    <ul>
      <li v-for="t in tags" :key="t.id">
        <button type="button" class="open" :aria-current="same(tagQuery(t.name), query) ? 'true' : undefined" :title="`Search for ${tagQuery(t.name)}`" @click="emit('open', t)">
          <span class="dot" :style="t.color ? { background: t.color } : undefined" aria-hidden="true" />
          <span class="name">{{ t.name }}</span>
          <span class="n tnum">{{ fmt(t.count) }}</span>
        </button>
      </li>
    </ul>
  </nav>
</template>

<style scoped>
.tags {
  padding: 4px 8px 0;
}
h2 {
  margin: 12px 8px 4px;
  font-size: 12px;
  font-weight: 600;
  color: var(--frk-ink-muted);
}
ul {
  list-style: none;
  margin: 0;
  padding: 0;
}
.open {
  all: unset;
  box-sizing: border-box;
  width: 100%;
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
.dot {
  flex: none;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--frk-ink-muted);
}
.name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.n {
  flex: none;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
</style>
