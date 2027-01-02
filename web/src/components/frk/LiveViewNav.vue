<script setup lang="ts">
// The places of the app besides the mail itself: the people in it, every attachment in it, and the files as a tree (docs/spec/06 §5, §7, 15).
import { mdiAccountMultipleOutline, mdiFolderMultipleOutline, mdiPaperclip } from '@mdi/js'

export type Place = 'mail' | 'people' | 'shelf' | 'files'
defineProps<{ view: Place }>()
const emit = defineEmits<{ open: [place: Place] }>()
</script>

<template>
  <nav class="places" aria-label="Places">
    <button type="button" class="place" :aria-current="view === 'people' ? 'page' : undefined" @click="emit('open', view === 'people' ? 'mail' : 'people')">
      <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiAccountMultipleOutline" /></svg>
      <span>People</span>
    </button>
    <button type="button" class="place" :aria-current="view === 'shelf' ? 'page' : undefined" @click="emit('open', view === 'shelf' ? 'mail' : 'shelf')">
      <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiPaperclip" /></svg>
      <span>Attachments</span>
    </button>
    <button type="button" class="place" :aria-current="view === 'files' ? 'page' : undefined" @click="emit('open', view === 'files' ? 'mail' : 'files')">
      <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiFolderMultipleOutline" /></svg>
      <span>Files</span>
    </button>
  </nav>
</template>

<style scoped>
.places {
  display: flex;
  flex-direction: column;
  padding: 8px 8px 0;
}
.place {
  all: unset;
  box-sizing: border-box;
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 32px;
  padding: 0 8px;
  border-radius: var(--frk-radius-control);
  cursor: pointer;
}
.place:hover {
  background: var(--frk-hover);
}
.place[aria-current='page'] {
  background: var(--frk-select);
  font-weight: 600;
}
.place:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: -2px;
}
svg {
  width: 18px;
  height: 18px;
  fill: currentColor;
  flex: none;
}
</style>
