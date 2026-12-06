<script setup lang="ts">
// A pane divider. Draggable, and keyboard-resizable (Alt+arrows, or plain arrows when focused) per 12 §3.1.
import { ref } from 'vue'

const props = defineProps<{
  /** `vertical` divides left/right panes, `horizontal` divides top/bottom panes. */
  orientation: 'vertical' | 'horizontal'
  min: number
  max: number
  label: string
}>()
const size = defineModel<number>({ required: true })

const dragging = ref(false)
const clamp = (v: number) => Math.min(props.max, Math.max(props.min, Math.round(v)))

let startPos = 0
let startSize = 0
function down(e: PointerEvent) {
  dragging.value = true
  startPos = props.orientation === 'vertical' ? e.clientX : e.clientY
  startSize = size.value
  ;(e.currentTarget as HTMLElement).setPointerCapture(e.pointerId)
}
function move(e: PointerEvent) {
  if (!dragging.value) return
  const pos = props.orientation === 'vertical' ? e.clientX : e.clientY
  size.value = clamp(startSize + pos - startPos)
}
function up() {
  dragging.value = false
}
function key(e: KeyboardEvent) {
  const grow = props.orientation === 'vertical' ? 'ArrowRight' : 'ArrowDown'
  const shrink = props.orientation === 'vertical' ? 'ArrowLeft' : 'ArrowUp'
  const step = e.shiftKey ? 64 : 16
  if (e.key === grow) size.value = clamp(size.value + step)
  else if (e.key === shrink) size.value = clamp(size.value - step)
  else if (e.key === 'Home') size.value = props.min
  else if (e.key === 'End') size.value = props.max
  else return
  e.preventDefault()
}
</script>

<template>
  <div
    class="frk-resizer"
    :class="[orientation, { dragging }]"
    role="separator"
    tabindex="0"
    :aria-orientation="orientation"
    :aria-label="label"
    :aria-valuenow="size"
    :aria-valuemin="min"
    :aria-valuemax="max"
    @pointerdown="down"
    @pointermove="move"
    @pointerup="up"
    @pointercancel="up"
    @keydown="key"
    @dblclick="size = clamp((min + max) / 2)"
  />
</template>

<style scoped>
.frk-resizer {
  flex: none;
  position: relative;
  background: var(--frk-hairline);
  touch-action: none;
}
.frk-resizer.vertical {
  width: 1px;
  cursor: col-resize;
}
.frk-resizer.horizontal {
  height: 1px;
  cursor: row-resize;
}
/* Wider invisible hit area so a 1px line is still easy to grab. */
.frk-resizer::after {
  content: '';
  position: absolute;
  inset: 0;
}
.vertical::after {
  inset: 0 -4px;
}
.horizontal::after {
  inset: -4px 0;
}
.frk-resizer:hover,
.frk-resizer.dragging {
  background: var(--frk-registered);
}
.vertical:hover,
.vertical.dragging {
  box-shadow: 0 0 0 1px var(--frk-registered);
}
.horizontal:hover,
.horizontal.dragging {
  box-shadow: 0 0 0 1px var(--frk-registered);
}
</style>
