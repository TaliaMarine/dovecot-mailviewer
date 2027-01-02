<script setup lang="ts">
// A picture of a kind that cannot run (PNG, JPEG, GIF, WebP, BMP; never SVG), drawn by the browser from the attachment's own
// address. It fits the pane until the person zooms; + - 0 work when the picture is focused.
import { computed, ref } from 'vue'
import { mdiFitToPageOutline, mdiMagnifyMinusOutline, mdiMagnifyPlusOutline } from '@mdi/js'
import { stepZoom } from '@/preview/pdfHost'

const props = defineProps<{ src: string; name: string }>()
const emit = defineEmits<{ failed: [] }>()

const natural = ref<{ w: number; h: number } | null>(null)
const zoom = ref<number | null>(null) // null: fit the pane
const broken = ref(false)

const style = computed(() => (zoom.value && natural.value ? { width: `${Math.round(natural.value.w * zoom.value)}px`, maxWidth: 'none' } : {}))
const zoomText = computed(() => (zoom.value ? `${Math.round(zoom.value * 100)}%` : 'Fit'))

function onLoad(e: Event) {
  const img = e.target as HTMLImageElement
  natural.value = { w: img.naturalWidth, h: img.naturalHeight }
}
function onError() {
  broken.value = true
  emit('failed')
}
function step(dir: 1 | -1) {
  zoom.value = stepZoom(zoom.value ?? 1, dir)
}
function onKeydown(e: KeyboardEvent) {
  if (e.ctrlKey || e.metaKey || e.altKey) return
  if (e.key === '+' || e.key === '=') step(1)
  else if (e.key === '-') step(-1)
  else if (e.key === '0') zoom.value = null
  else if (e.key === '1') zoom.value = 1
  else return
  e.preventDefault()
}
</script>

<template>
  <div class="imgview" @keydown="onKeydown">
    <div class="pbar" role="toolbar" aria-label="Picture controls">
      <button type="button" class="pbtn" aria-label="Zoom out (-)" @click="step(-1)">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiMagnifyMinusOutline" /></svg>
      </button>
      <span class="zoom tnum">{{ zoomText }}</span>
      <button type="button" class="pbtn" aria-label="Zoom in (+)" @click="step(1)">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiMagnifyPlusOutline" /></svg>
      </button>
      <button type="button" class="pbtn" :aria-pressed="zoom === null" title="Fit the picture to the pane (0)" @click="zoom = null">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiFitToPageOutline" /></svg>
        Fit
      </button>
      <button type="button" class="pbtn" :aria-pressed="zoom === 1" title="Show every pixel (1)" @click="zoom = zoom === 1 ? null : 1">Actual size</button>
      <span v-if="natural" class="dims tnum">{{ natural.w }} × {{ natural.h }} px</span>
    </div>
    <p v-if="broken" class="pmsg bad" role="alert">This picture could not be read. It may be damaged. Download it to try another program.</p>
    <div v-else class="stage" tabindex="0" :aria-label="`Picture ${props.name}. Plus and minus zoom, 0 fits it to the pane.`" role="group">
      <img :src="props.src" :alt="props.name" referrerpolicy="no-referrer" decoding="async" :class="{ fit: zoom === null }" :style="style" @load="onLoad" @error="onError" />
    </div>
  </div>
</template>

<style scoped src="./previewButtons.css"></style>
<style scoped>
.imgview {
  display: flex;
  flex-direction: column;
  min-height: 0;
  height: 100%;
}
.imgview > .pmsg {
  margin: 12px;
}
.stage {
  flex: 1 1 auto;
  min-height: 240px;
  overflow: auto;
  display: grid;
  place-items: center;
  padding: 12px;
  background: var(--frk-frame);
}
.stage:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: -2px;
}
img {
  display: block;
  background: var(--frk-paper);
}
img.fit {
  max-width: 100%;
  max-height: 100%;
  object-fit: contain;
}
.zoom {
  min-width: 3em;
  text-align: center;
  font-size: 13px;
}
.dims {
  margin-left: auto;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
</style>
