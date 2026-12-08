<script setup lang="ts">
// The timeline (05 §5, docs/spec/20 P2): how the matching mail is spread over the months, oldest on the left. One
// series, so one colour (the accent) and no legend: the heading says what is plotted. Each bar is a button: choosing
// it makes the query's date `yyyy-mm`, and choosing the chosen month again takes the date back out. Months with no
// mail are drawn as nothing and skipped by the arrow keys. The table under the chart gives the same counts.
import { computed, ref } from 'vue'
import type { HistogramBucket } from '@/composables/useSearch'
import { DRAG_THRESHOLD, nearestWithMail } from '@/search/scrub'

const props = defineProps<{ buckets: readonly HistogramBucket[]; chosen: string | null }>()
const emit = defineEmits<{ choose: [month: string] }>()

const BAR_MAX = 56 // px: the tallest bar. The scale is linear from zero, so a bar's height is its share of the peak.

interface Slot {
  month: string
  count: number
  label: string
  year: string | null
}

const monthName = (month: string) => {
  const [y, m] = month.split('-').map(Number)
  return new Date(Date.UTC(y!, m! - 1, 1)).toLocaleString('en', { month: 'long', year: 'numeric', timeZone: 'UTC' })
}

/** Every month from the first to the last one the server counted, so the time between two bars is visible. */
const slots = computed<Slot[]>(() => {
  if (props.buckets.length === 0) return []
  const counts = new Map(props.buckets.map((b) => [b.month, b.count]))
  const first = props.buckets[0]!.month
  const last = props.buckets[props.buckets.length - 1]!.month
  const out: Slot[] = []
  let [y, m] = first.split('-').map(Number) as [number, number]
  const [ly, lm] = last.split('-').map(Number) as [number, number]
  while (y < ly || (y === ly && m <= lm)) {
    const month = `${y}-${String(m).padStart(2, '0')}`
    const count = counts.get(month) ?? 0
    out.push({ month, count, label: `${monthName(month)}: ${count.toLocaleString('en')} ${count === 1 ? 'message' : 'messages'}`, year: m === 1 ? String(y) : null })
    m++
    if (m > 12) {
      m = 1
      y++
    }
  }
  return out
})

const peak = computed(() => slots.value.reduce((best, s) => (s.count > best.count ? s : best), { month: '', count: 0 } as Slot))
const total = computed(() => props.buckets.reduce((sum, b) => sum + b.count, 0))
const height = (count: number) => (peak.value.count > 0 ? Math.max(2, Math.round((count / peak.value.count) * BAR_MAX)) : 0)

// Years are labelled along the axis when there is room; a long span labels every fifth year.
const yearLabels = computed(() => {
  const years = slots.value.filter((s) => s.year !== null)
  const every = years.length > 20 ? 5 : 1
  return years.filter((_, i) => i % every === 0)
})
const indexOf = (month: string) => slots.value.findIndex((s) => s.month === month)

const groupEl = ref<HTMLElement>()
const barsEl = ref<HTMLElement>()

// Dragging across the bars follows the pointer and, on release, opens the month under it. A press that moves less than a
// few pixels is a click and is left to the bar's own button.
const scrub = ref(-1) // the bar being dragged over
let press: { x: number; id: number; moved: boolean } | null = null
let justDragged = false
const hasMail = computed(() => slots.value.map((s) => s.count > 0))
const spans = () =>
  Array.from(barsEl.value?.querySelectorAll<HTMLElement>('button.bar') ?? []).map((b) => {
    const r = b.getBoundingClientRect()
    return { left: r.left, right: r.right }
  })

function down(e: PointerEvent) {
  if (e.button !== 0 || slots.value.length === 0) return
  press = { x: e.clientX, id: e.pointerId, moved: false }
}
function move(e: PointerEvent) {
  if (!press) return
  if (!press.moved) {
    if (Math.abs(e.clientX - press.x) < DRAG_THRESHOLD) return
    press.moved = true
    barsEl.value?.setPointerCapture(press.id)
  }
  scrub.value = nearestWithMail(spans(), hasMail.value, e.clientX)
}
function up() {
  const p = press
  press = null
  if (!p?.moved) return
  justDragged = true
  window.setTimeout(() => (justDragged = false), 0)
  const i = scrub.value
  scrub.value = -1
  if (i >= 0) emit('choose', slots.value[i]!.month)
}
function cancel() {
  press = null
  scrub.value = -1
}
function click(month: string) {
  if (!justDragged) emit('choose', month)
}
const bars = () => Array.from(groupEl.value?.querySelectorAll<HTMLButtonElement>('button.bar:not(:disabled)') ?? [])

// Arrow keys move between the months that have mail, Home and End go to the first and last.
function onKey(e: KeyboardEvent) {
  const list = bars()
  const i = list.indexOf(document.activeElement as HTMLButtonElement)
  if (i < 0) return
  let next = -1
  if (e.key === 'ArrowRight' || e.key === 'ArrowDown') next = Math.min(list.length - 1, i + 1)
  else if (e.key === 'ArrowLeft' || e.key === 'ArrowUp') next = Math.max(0, i - 1)
  else if (e.key === 'Home') next = 0
  else if (e.key === 'End') next = list.length - 1
  else return
  e.preventDefault()
  list[next]?.focus()
}

</script>

<template>
  <section class="timeline" aria-labelledby="timeline-title">
    <div class="head">
      <h2 id="timeline-title">Messages by month</h2>
      <span class="total tnum">{{ total.toLocaleString('en') }} in all</span>
    </div>

    <p v-if="slots.length === 0" class="empty">None of these messages has a date to place on the timeline.</p>

    <template v-else>
      <div ref="groupEl" class="chart" role="group" aria-label="Messages by month. Arrow keys move between months; Enter chooses one." @keydown="onKey">
        <div ref="barsEl" class="bars" @pointerdown="down" @pointermove="move" @pointerup="up" @pointercancel="cancel">
          <button
            v-for="(s, i) in slots"
            :key="s.month"
            type="button"
            class="bar"
            :class="{ scrub: i === scrub }"
            :data-month="s.month"
            :disabled="s.count === 0"
            :aria-pressed="chosen === s.month"
            :aria-label="s.label"
            @click="click(s.month)"
          >
            <span class="fill" :style="{ height: `${height(s.count)}px` }" aria-hidden="true" />
            <span class="tip" aria-hidden="true">{{ s.label }}</span>
          </button>
        </div>
        <div class="axis" aria-hidden="true">
          <span v-for="y in yearLabels" :key="y.month" class="year" :style="{ left: `${(indexOf(y.month) / slots.length) * 100}%` }">{{ y.year }}</span>
        </div>
        <p v-if="peak.count > 0" class="peak tnum" aria-hidden="true">{{ peak.month ? monthName(peak.month) : '' }}: {{ peak.count.toLocaleString('en') }}</p>
      </div>

      <details class="table">
        <summary>Counts by month</summary>
        <table>
          <caption class="sr-only">Messages that arrived in each month</caption>
          <thead>
            <tr><th scope="col">Month</th><th scope="col">Messages</th></tr>
          </thead>
          <tbody>
            <tr v-for="s in slots.filter((x) => x.count > 0)" :key="s.month">
              <th scope="row">{{ monthName(s.month) }}</th>
              <td class="tnum">{{ s.count.toLocaleString('en') }}</td>
            </tr>
          </tbody>
        </table>
      </details>
    </template>
  </section>
</template>

<style scoped>
.timeline {
  flex: none;
  padding: 10px 12px 8px;
  border-bottom: 1px solid var(--frk-hairline);
  background: var(--frk-frame);
}
.head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
}
h2 {
  margin: 0;
  font-size: 13px;
  font-weight: 700;
}
.total {
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.empty {
  margin: 8px 0 4px;
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.chart {
  position: relative;
  margin-top: 8px;
}
.bars {
  touch-action: none; /* a horizontal drag scrubs; it must not scroll the page */
  user-select: none;
  display: flex;
  align-items: flex-end;
  gap: 2px; /* the surface gap between neighbouring bars (marks-and-anatomy) */
  height: 72px;
  padding-top: 14px; /* room for the tooltip above the tallest bar */
  border-bottom: 1px solid var(--frk-hairline); /* the baseline: a hairline, never dashed */
}
.bar {
  all: unset;
  position: relative;
  display: flex;
  align-items: flex-end;
  flex: 1 1 0;
  min-width: 3px;
  max-width: 24px;
  height: 100%;
  cursor: pointer;
}
.bar:disabled {
  cursor: default;
}
.bar:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 1px;
}
.fill {
  display: block;
  width: 100%;
  border-radius: 4px 4px 0 0; /* rounded at the data end only, square on the baseline */
  background: var(--frk-registered);
}
.bar[aria-pressed='true'] .fill {
  background: var(--frk-ink);
}
.bar.scrub .fill,
.bar:hover:not(:disabled) .fill {
  filter: brightness(1.12);
}
.tip {
  position: absolute;
  bottom: calc(100% + 4px);
  left: 50%;
  transform: translateX(-50%);
  padding: 3px 7px;
  border-radius: var(--frk-radius-control);
  font-size: 12px;
  white-space: nowrap;
  color: var(--frk-paper);
  background: var(--frk-ink);
  opacity: 0;
  pointer-events: none;
  z-index: 2;
}
.bar:hover .tip,
.bar.scrub .tip,
.bar:focus-visible .tip {
  opacity: 1;
}
.axis {
  position: relative;
  height: 16px;
  margin-top: 2px;
}
.year {
  position: absolute;
  top: 0;
  font-size: 11px;
  color: var(--frk-ink-muted);
  white-space: nowrap;
}
.peak {
  margin: 2px 0 0;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.table {
  margin-top: 6px;
  font-size: 13px;
}
.table summary {
  cursor: pointer;
  color: var(--frk-registered);
  width: max-content;
}
.table table {
  margin-top: 6px;
  border-collapse: collapse;
  width: 100%;
}
.table th,
.table td {
  padding: 3px 6px;
  text-align: left;
  border-bottom: 1px solid var(--frk-hairline);
}
.table td {
  text-align: right;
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
