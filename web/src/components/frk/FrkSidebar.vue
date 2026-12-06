<script setup lang="ts">
import { computed } from 'vue'
import { mdiEmailOutline, mdiPaperclip, mdiFolderOutline, mdiFolderOpenOutline, mdiBriefcaseOutline, mdiReceiptTextOutline } from '@mdi/js'
import { useMailStore } from '@/stores/mail'
import { BUNDLES, MAILBOXES, NOW, runQuery, type Chip } from '@/prototype/data'
import { categorical } from '@/theme/tokens'
import { useThemeMode } from '@/theme/useThemeMode'

const store = useMailStore()
const { name: themeName } = useThemeMode()
const emit = defineEmits<{ navigate: [] }>()

interface Lens {
  id: string
  label: string
  icon: string
  chips: Chip[]
}
const c = (key: string, value: string): Chip => ({ key, value, negate: false })

const LENSES: Lens[] = [
  { id: 'unread', label: 'Unread', icon: mdiEmailOutline, chips: [c('is', 'unread')] },
  { id: 'attachments', label: 'With attachments', icon: mdiPaperclip, chips: [c('has', 'attachment')] },
  { id: 'ghent', label: 'Ghent renovation', icon: mdiBriefcaseOutline, chips: [c('from', 'acme.be'), c('date', '2025')] },
  { id: 'taxes', label: '2025 taxes', icon: mdiReceiptTextOutline, chips: [c('tag', '2025-taxes')] },
]

const WEEK = 7 * 86_400_000
const SPARK_W = 36
const SPARK_H = 14

interface LensView extends Lens {
  count: number
  spark: string
}

const lensViews = computed<LensView[]>(() =>
  LENSES.map((l) => {
    const hits = runQuery(store.all, l.chips, '', store.isRead)
    // 12 weekly buckets, oldest first.
    const buckets = new Array<number>(12).fill(0)
    for (const m of hits) {
      const w = Math.floor((NOW - m.date) / WEEK)
      if (w >= 0 && w < 12) buckets[11 - w] = (buckets[11 - w] ?? 0) + 1
    }
    const max = Math.max(1, ...buckets)
    const pts = buckets.map((v, i) => `${((i / 11) * SPARK_W).toFixed(1)},${(SPARK_H - 1 - (v / max) * (SPARK_H - 2)).toFixed(1)}`)
    return { ...l, count: hits.length, spark: pts.join(' ') }
  }),
)

const bundleCounts = computed(() => {
  const m = new Map<string, number>()
  for (const x of store.all) m.set(x.bundle, (m.get(x.bundle) ?? 0) + 1)
  return m
})
const mailboxCounts = computed(() => {
  const m = new Map<string, number>()
  for (const x of store.all) m.set(x.mailbox, (m.get(x.mailbox) ?? 0) + 1)
  return m
})
const bundleColor = (i: number) => categorical[themeName.value][i] ?? 'currentColor'

const same = (a: readonly Chip[], b: readonly Chip[]) =>
  a.length === b.length && a.every((x, i) => x.key === b[i]?.key && x.value === b[i]?.value && x.negate === b[i]?.negate)
const isActive = (chips: readonly Chip[]) => store.text === '' && same(store.chips, chips)

function go(chips: Chip[]) {
  store.setChips(chips)
  emit('navigate')
}
const fmt = (n: number) => n.toLocaleString('en')
</script>

<template>
  <nav class="side" aria-label="Lenses, bundles and mailboxes">
    <section>
      <h2>Lenses</h2>
      <ul>
        <li v-for="l in lensViews" :key="l.id">
          <button type="button" class="item" :class="{ on: isActive(l.chips) }" :aria-current="isActive(l.chips) ? 'page' : undefined" @click="go(l.chips)">
            <svg class="ic" viewBox="0 0 24 24" aria-hidden="true"><path :d="l.icon" /></svg>
            <span class="lbl">{{ l.label }}</span>
            <svg class="spark" :viewBox="`0 0 ${SPARK_W} ${SPARK_H}`" aria-hidden="true"><polyline :points="l.spark" /></svg>
            <span class="n tnum">{{ fmt(l.count) }}</span>
          </button>
        </li>
      </ul>
    </section>

    <section>
      <h2>Bundles</h2>
      <ul>
        <li v-for="(b, i) in BUNDLES" :key="b.key">
          <button type="button" class="item" :class="{ on: isActive([c('bundle', b.key)]) }" @click="go([c('bundle', b.key)])">
            <span class="dot" :style="{ background: bundleColor(i) }" aria-hidden="true" />
            <span class="lbl">{{ b.label }}</span>
            <span class="n tnum">{{ fmt(bundleCounts.get(b.key) ?? 0) }}</span>
          </button>
        </li>
      </ul>
    </section>

    <section>
      <h2>Mailboxes</h2>
      <ul>
        <li v-for="mb in MAILBOXES" :key="mb">
          <button type="button" class="item" :class="{ on: isActive([c('in', mb.toLowerCase())]) }" @click="go([c('in', mb.toLowerCase())])">
            <svg class="ic" viewBox="0 0 24 24" aria-hidden="true">
              <path :d="isActive([c('in', mb.toLowerCase())]) ? mdiFolderOpenOutline : mdiFolderOutline" />
            </svg>
            <span class="lbl">{{ mb }}</span>
            <span class="n tnum">{{ fmt(mailboxCounts.get(mb) ?? 0) }}</span>
          </button>
        </li>
      </ul>
    </section>
  </nav>
</template>

<style scoped>
.side {
  height: 100%;
  overflow: auto;
  padding: 8px 8px 24px;
  background: var(--frk-frame);
  box-sizing: border-box;
}
h2 {
  margin: 16px 8px 4px;
  font-size: 12px;
  font-weight: 600;
  color: var(--frk-ink-muted);
}
ul {
  list-style: none;
  margin: 0;
  padding: 0;
}
.item {
  all: unset;
  box-sizing: border-box;
  width: 100%;
  display: flex;
  align-items: center;
  gap: 8px;
  height: 30px;
  padding: 0 8px;
  border-radius: var(--frk-radius-control);
  cursor: pointer;
  position: relative;
}
.item:hover {
  background: var(--frk-hover);
}
.item.on {
  background: var(--frk-select);
  font-weight: 600;
}
.item.on::before {
  content: '';
  position: absolute;
  left: 0;
  top: 6px;
  bottom: 6px;
  width: 2px;
  border-radius: var(--frk-radius-mark);
  background: var(--frk-registered);
}
.item:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: -2px;
}
.ic {
  width: 18px;
  height: 18px;
  fill: currentColor;
  flex: none;
  color: var(--frk-ink-muted);
}
.dot {
  width: 10px;
  height: 10px;
  margin: 0 4px;
  border-radius: var(--frk-radius-mark);
  flex: none;
}
.lbl {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.spark {
  width: 36px;
  height: 14px;
  flex: none;
  fill: none;
  stroke: var(--frk-registered);
  stroke-width: 1.25;
  stroke-linejoin: round;
  opacity: 0.8;
}
.n {
  flex: none;
  min-width: 28px;
  text-align: right;
  color: var(--frk-ink-muted);
  font-size: 12px;
}
</style>
