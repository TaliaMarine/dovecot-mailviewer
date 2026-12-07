<script setup lang="ts">
// The lenses of the sidebar (docs/spec/05 §6): saved queries, each with how many messages it shows, how many of them are
// new since it was last opened, and the last 12 weeks of arrivals. Opening one runs its query in the search box.
import { sparkHeights, type Lens, type LensTemplate } from '@/composables/useLenses'

defineProps<{ lenses: readonly Lens[]; templates: readonly LensTemplate[]; query: string }>()
const emit = defineEmits<{ open: [lens: Lens]; remove: [lens: Lens]; addTemplate: [template: LensTemplate] }>()

const BAR = 2 // px wide
const GAP = 2 // the surface gap between bars (marks-and-anatomy)
const HEIGHT = 16
const fmt = (n: number) => n.toLocaleString('en')
const same = (a: string, b: string) => a.trim() === b.trim()
const total = (l: Lens) => l.weeks.reduce((sum, n) => sum + n, 0)
const width = (l: Lens) => l.weeks.length * (BAR + GAP) - GAP
</script>

<template>
  <nav class="lenses" aria-label="Lenses">
    <h2>Lenses</h2>
    <ul v-if="lenses.length" aria-label="Saved lenses">
      <li v-for="l in lenses" :key="l.id" class="row">
        <button type="button" class="open" :aria-current="same(l.query, query) ? 'true' : undefined" :title="l.query" @click="emit('open', l)">
          <span class="name">{{ l.name }}</span>
          <span v-if="l.problem" class="bad">Needs attention</span>
          <template v-else>
            <span v-if="l.new > 0" class="new tnum">{{ fmt(l.new) }} new</span>
            <span class="n tnum">{{ fmt(l.count) }}</span>
            <svg class="spark" :width="width(l)" :height="HEIGHT" aria-hidden="true">
              <rect
                v-for="(h, i) in sparkHeights(l.weeks, HEIGHT)"
                :key="i"
                :x="i * (BAR + GAP)"
                :y="HEIGHT - h"
                :width="BAR"
                :height="h"
                rx="1"
              />
            </svg>
            <span class="sr-only">{{ fmt(total(l)) }} arrived in the last 12 weeks</span>
          </template>
        </button>
        <button type="button" class="del" :aria-label="`Delete the lens ${l.name}`" title="Delete this lens" @click="emit('remove', l)">×</button>
        <p v-if="l.problem" class="problem" role="status">{{ l.problem }}.</p>
      </li>
    </ul>
    <p v-else class="none">No lenses yet. Search for something, then choose “Save as a lens”.</p>

    <details v-if="templates.length" class="templates">
      <summary>Start from a template</summary>
      <ul aria-label="Lens templates">
        <li v-for="t in templates" :key="t.name">
          <button type="button" class="tpl" :title="t.query" @click="emit('addTemplate', t)">{{ t.name }}</button>
        </li>
      </ul>
    </details>
  </nav>
</template>

<style scoped>
.lenses {
  flex: none;
  max-height: 45%;
  overflow-y: auto;
  padding: 12px 8px 8px;
  background: var(--frk-frame);
  color: var(--frk-ink);
  border-bottom: 1px solid var(--frk-hairline);
}
h2 {
  margin: 0 4px 6px;
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0.06em;
  text-transform: uppercase;
  color: var(--frk-ink-muted);
}
ul {
  list-style: none;
  margin: 0;
  padding: 0;
}
.row {
  position: relative;
  display: flex;
  flex-wrap: wrap;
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
  min-height: 32px;
  padding: 4px 8px;
  border-radius: var(--frk-radius-control);
  cursor: pointer;
  font-size: 14px;
}
.open:hover {
  background: var(--frk-hover);
}
.open[aria-current='true'] {
  background: var(--frk-select);
  color: var(--frk-registered);
  font-weight: 600;
}
.open:focus-visible,
.del:focus-visible,
.tpl:focus-visible,
.templates summary:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.n {
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.new {
  padding: 0 6px;
  border-radius: 9px;
  font-size: 12px;
  font-weight: 600;
  color: var(--frk-on-accent);
  background: var(--frk-registered);
}
.bad {
  font-size: 12px;
  color: var(--frk-franked);
}
.spark {
  flex: none;
  fill: var(--frk-registered);
}
.del {
  all: unset;
  flex: none;
  display: grid;
  place-items: center;
  width: 28px;
  height: 28px;
  border-radius: var(--frk-radius-control);
  cursor: pointer;
  color: var(--frk-ink-muted);
  opacity: 0;
}
.row:hover .del,
.row:focus-within .del {
  opacity: 1;
}
.del:hover {
  background: var(--frk-hover);
  color: var(--frk-ink);
}
.problem {
  flex-basis: 100%;
  margin: 0 8px 4px;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.none {
  margin: 4px;
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.templates {
  margin: 6px 4px 0;
  font-size: 13px;
}
.templates summary {
  cursor: pointer;
  color: var(--frk-registered);
  width: max-content;
}
.tpl {
  all: unset;
  display: block;
  padding: 4px 6px;
  border-radius: var(--frk-radius-control);
  cursor: pointer;
}
.tpl:hover {
  background: var(--frk-hover);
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
