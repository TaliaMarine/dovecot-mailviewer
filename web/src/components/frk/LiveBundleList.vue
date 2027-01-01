<script setup lang="ts">
// The bundles in the sidebar (docs/spec/06 §2): mail sorted by intent, each with how many messages it holds. Choosing one searches
// for it. This is a view: nothing is moved, and nothing is written to the mail server.
import { computed } from 'vue'
import { tagColor } from '@/composables/useTags'
import { BUNDLE_HUES, bundleQuery, type BundleEntry } from '@/composables/useBundles'

const props = defineProps<{ bundles: readonly BundleEntry[]; pending: number; query: string }>()
const emit = defineEmits<{ open: [name: string] }>()
const fmt = (n: number) => n.toLocaleString('en')
const same = (a: string, b: string) => a.trim() === b.trim()
/** Personal is off by default (06 §2): it is listed once a correction has put mail there. */
const shown = computed(() => props.bundles.filter((b) => b.automatic || b.count > 0))
</script>

<template>
  <nav v-if="shown.length" class="bundles" aria-label="Bundles">
    <h2>Bundles</h2>
    <ul>
      <li v-for="b in shown" :key="b.name">
        <button
          type="button"
          class="open"
          :aria-current="same(bundleQuery(b.name), query) ? 'true' : undefined"
          :title="`${b.about} Search for ${bundleQuery(b.name)}`"
          @click="emit('open', b.name)"
        >
          <span class="dot" :style="{ background: tagColor(BUNDLE_HUES[b.name]) }" aria-hidden="true" />
          <span class="name">{{ b.label }}</span>
          <span class="n tnum" :aria-label="`${fmt(b.count)} ${b.count === 1 ? 'message' : 'messages'}`">{{ fmt(b.count) }}</span>
        </button>
      </li>
    </ul>
    <p v-if="pending > 0" class="note" role="status">{{ fmt(pending) }} {{ pending === 1 ? 'message is' : 'messages are' }} still being sorted.</p>
  </nav>
</template>

<style scoped>
.bundles {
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
.note {
  margin: 4px 8px 0;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
</style>
