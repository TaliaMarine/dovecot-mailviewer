<script setup lang="ts">
// The timeline density ribbon (12 §1, §4): mail volume per month for the current query,
// stacked by bundle, newest at the top. Drag to jump, or focus it and use the keyboard.
import { computed, onMounted, ref, watch } from 'vue'
import { useBoxSize } from '@/composables/useBoxSize'
import { BUNDLES, NOW, type Msg } from '@/prototype/data'
import { categorical, tokens, type ThemeName } from '@/theme/tokens'

const props = defineProps<{
  /** Current results, newest first. */
  items: readonly Msg[]
  /** Index of the message at the top of the list. */
  topIndex: number
  theme: ThemeName
  /** Earliest date on the axis (epoch ms). */
  start: number
}>()
const emit = defineEmits<{ jump: [index: number] }>()

const monthOf = (ms: number, base: Date) => {
  const d = new Date(ms)
  return (base.getUTCFullYear() - d.getUTCFullYear()) * 12 + (base.getUTCMonth() - d.getUTCMonth())
}
const newest = new Date(NOW)
/** Bands, index 0 = newest month. */
const M = computed(() => monthOf(props.start, newest) + 1)
const bundleIndex = new Map(BUNDLES.map((b, i) => [b.key as string, i]))

const buckets = computed(() => {
  const counts = new Int32Array(M.value * BUNDLES.length)
  const totals = new Int32Array(M.value)
  for (const m of props.items) {
    const b = monthOf(m.date, newest)
    if (b < 0 || b >= M.value) continue
    counts[b * BUNDLES.length + (bundleIndex.get(m.bundle) ?? 0)]!++
    totals[b]!++
  }
  return { counts, totals, max: Math.max(1, ...totals) }
})

const monthLabel = (band: number) => {
  const d = new Date(Date.UTC(newest.getUTCFullYear(), newest.getUTCMonth() - band, 1))
  return d.toLocaleString('en-GB', { month: 'long', year: 'numeric', timeZone: 'UTC' })
}
const bandOfIndex = (i: number) => {
  const m = props.items[Math.max(0, Math.min(props.items.length - 1, i))]
  return m ? Math.max(0, Math.min(M.value - 1, monthOf(m.date, newest))) : 0
}

/** First list index whose message is in or older than the given band. Items are newest first. */
function indexForBand(band: number): number {
  let lo = 0
  let hi = props.items.length
  while (lo < hi) {
    const mid = (lo + hi) >> 1
    if (monthOf(props.items[mid]!.date, newest) >= band) hi = mid
    else lo = mid + 1
  }
  return Math.min(lo, Math.max(0, props.items.length - 1))
}

const root = ref<HTMLElement>()
const canvas = ref<HTMLCanvasElement>()
const { height: measured } = useBoxSize(root, { width: 0, height: 400 })
const height = computed(() => Math.max(40, measured.value))
const WIDTH = 14 // ribbon width in px; the hit area is wider (see CSS)

function draw() {
  const cv = canvas.value
  if (!cv) return
  const dpr = window.devicePixelRatio || 1
  cv.width = Math.round(WIDTH * dpr)
  cv.height = Math.round(height.value * dpr)
  const ctx = cv.getContext('2d')
  if (!ctx) return
  ctx.scale(dpr, dpr)
  ctx.clearRect(0, 0, WIDTH, height.value)
  const band = height.value / M.value
  const palette = categorical[props.theme]
  const { counts, totals, max } = buckets.value
  for (let b = 0; b < M.value; b++) {
    const y = b * band
    const h = Math.max(1, band - 0.5)
    const total = totals[b]!
    if (total === 0) continue
    // sqrt keeps quiet months visible next to a burst of hundreds.
    const len = Math.max(2, Math.sqrt(total / max) * WIDTH)
    let x = 0
    for (let k = 0; k < BUNDLES.length; k++) {
      const c = counts[b * BUNDLES.length + k]!
      if (!c) continue
      const w = (c / total) * len
      ctx.fillStyle = palette[k] ?? tokens[props.theme].ink
      ctx.fillRect(x, y, Math.max(1, w), h)
      x += w
    }
  }
  // Year ticks on the right edge: January bands.
  ctx.fillStyle = tokens[props.theme].ink
  ctx.globalAlpha = 0.5
  for (let b = 0; b < M.value; b++) {
    const d = new Date(Date.UTC(newest.getUTCFullYear(), newest.getUTCMonth() - b, 1))
    if (d.getUTCMonth() === 0) ctx.fillRect(WIDTH - 4, b * band + band - 1, 4, 1)
  }
  ctx.globalAlpha = 1
}
watch([buckets, height, () => props.theme], draw)
onMounted(draw)

const bandPx = computed(() => height.value / M.value)
const thumbTop = computed(() => bandOfIndex(props.topIndex) * bandPx.value)

// pointer
const hover = ref<{ y: number; band: number } | null>(null)
const dragging = ref(false)
const cursorBand = ref<number | null>(null) // keyboard cursor, jumps on Enter

function bandAt(e: PointerEvent): { y: number; band: number } {
  const r = root.value!.getBoundingClientRect()
  const y = Math.max(0, Math.min(r.height - 1, e.clientY - r.top))
  return { y, band: Math.min(M.value - 1, Math.floor(y / bandPx.value)) }
}
function down(e: PointerEvent) {
  dragging.value = true
  ;(e.currentTarget as HTMLElement).setPointerCapture(e.pointerId)
  cursorBand.value = null
  const p = bandAt(e)
  hover.value = p
  emit('jump', indexForBand(p.band))
}
let raf = 0
function move(e: PointerEvent) {
  const p = bandAt(e)
  hover.value = p
  if (dragging.value && !raf) {
    raf = requestAnimationFrame(() => {
      raf = 0
      emit('jump', indexForBand(hover.value?.band ?? p.band))
    })
  }
}
function up() {
  dragging.value = false
}
function leave() {
  if (!dragging.value) hover.value = null
}

const current = computed(() => cursorBand.value ?? bandOfIndex(props.topIndex))
const countFor = (band: number) => buckets.value.totals[band] ?? 0
const valueText = computed(() => {
  const n = countFor(current.value)
  return `${monthLabel(current.value)}, ${n.toLocaleString('en')} ${n === 1 ? 'message' : 'messages'}`
})

function key(e: KeyboardEvent) {
  const at = cursorBand.value ?? bandOfIndex(props.topIndex)
  const clamp = (b: number) => Math.max(0, Math.min(M.value - 1, b))
  // Up is newer, so it lowers the band number.
  const moves: Record<string, number> = { ArrowUp: at - 1, ArrowDown: at + 1, PageUp: at - 12, PageDown: at + 12, Home: 0, End: M.value - 1 }
  if (e.key in moves) {
    cursorBand.value = clamp(moves[e.key]!)
    e.preventDefault()
  } else if (e.key === 'Enter' || e.key === ' ') {
    emit('jump', indexForBand(at))
    cursorBand.value = null
    e.preventDefault()
  } else if (e.key === 'Escape') {
    cursorBand.value = null
  }
}
</script>

<template>
  <div
    ref="root"
    class="scrubber"
    role="slider"
    tabindex="0"
    aria-orientation="vertical"
    aria-label="Timeline. Arrow keys move one month, Page Up and Page Down one year, Enter jumps."
    :aria-valuemin="0"
    :aria-valuemax="M - 1"
    :aria-valuenow="M - 1 - current"
    :aria-valuetext="valueText"
    @pointerdown="down"
    @pointermove="move"
    @pointerup="up"
    @pointercancel="up"
    @pointerleave="leave"
    @keydown="key"
    @blur="cursorBand = null"
  >
    <div class="strip" aria-hidden="true">
      <canvas ref="canvas" :style="{ width: `${WIDTH}px`, height: `${height}px` }" />
      <div class="thumb" :style="{ top: `${thumbTop}px`, height: `${Math.max(3, bandPx)}px` }" />
      <div v-if="cursorBand != null" class="thumb ghost" :style="{ top: `${cursorBand * bandPx}px`, height: `${Math.max(3, bandPx)}px` }" />
    </div>
    <div v-if="hover || cursorBand != null" class="tip" :style="{ top: `${hover && cursorBand == null ? hover.y : cursorBand! * bandPx}px` }" aria-hidden="true">
      {{ monthLabel(hover && cursorBand == null ? hover.band : cursorBand!) }} ·
      <span class="tnum">{{ countFor(hover && cursorBand == null ? hover.band : cursorBand!).toLocaleString('en') }}</span>
    </div>
  </div>
</template>

<style scoped>
.scrubber {
  position: relative;
  /* The ribbon is 14px, but the hit area is 24px so it meets WCAG 2.2 target size (2.5.8). */
  width: 24px;
  height: 100%;
  flex: none;
  cursor: ns-resize;
  touch-action: none;
  user-select: none;
}
.strip {
  position: absolute;
  inset: 0 0 0 auto;
  width: 14px;
  background: var(--frk-frame);
}
canvas {
  display: block;
}
.thumb {
  position: absolute;
  left: 0;
  right: 0;
  box-sizing: border-box;
  border-top: 2px solid var(--frk-registered);
  border-bottom: 2px solid var(--frk-registered);
  background: color-mix(in srgb, var(--frk-registered) 22%, transparent);
  pointer-events: none;
  transition: top 100ms var(--frk-ease);
}
.thumb.ghost {
  border-style: dashed;
  background: transparent;
}
.tip {
  position: absolute;
  right: 30px;
  transform: translateY(-50%);
  z-index: 10;
  padding: 3px 8px;
  white-space: nowrap;
  font-size: 12px;
  background: var(--frk-paper);
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  pointer-events: none;
}
.scrubber:focus-visible {
  outline-offset: -2px;
}
</style>
