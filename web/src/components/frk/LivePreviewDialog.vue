<script setup lang="ts">
// A modal window around LiveFilePreview, opened from a list of attachments (the reader now, the file browser later).
import { ref } from 'vue'
import { mdiClose } from '@mdi/js'
import LiveFilePreview from './LiveFilePreview.vue'

export interface PreviewTarget {
  messageId: string
  index: number
  filename: string
  mime: string
  size: number
}

const dialog = ref<HTMLDialogElement>()
const file = ref<PreviewTarget | null>(null)
let opener: HTMLElement | null = null

/** Opens the window for one attachment. Focus goes back to where it was when the window closes. */
function show(target: PreviewTarget) {
  opener = document.activeElement instanceof HTMLElement ? document.activeElement : null
  file.value = target
  dialog.value?.showModal()
}
/**
 * Keys typed in the window belong to it: the mail list behind must not move on j and k. Escape closes it by hand (its native
 * closing would be a keydown the list's handler sees too), except in a search box that still has text, where it clears the box.
 */
function onKeydown(e: KeyboardEvent) {
  e.stopPropagation()
  if (e.key !== 'Escape') return
  const t = e.target
  if (t instanceof HTMLInputElement && t.type === 'search' && t.value !== '') return
  e.preventDefault()
  dialog.value?.close()
}
function onClose() {
  file.value = null // the preview is taken down, which stops anything it was still fetching
  opener?.focus()
  opener = null
}
defineExpose({ show })
</script>

<template>
  <dialog ref="dialog" class="previewdlg" :aria-label="file ? `Preview of ${file.filename}` : 'Preview'" @close="onClose" @keydown="onKeydown">
    <button type="button" class="pbtn closebtn" aria-label="Close the preview (Esc)" @click="dialog?.close()">
      <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiClose" /></svg>
      Close
    </button>
    <LiveFilePreview v-if="file" :key="`${file.messageId}/${file.index}`" v-bind="file" />
  </dialog>
</template>

<style scoped src="./previewButtons.css"></style>
<style scoped>
.previewdlg {
  width: min(1100px, calc(100vw - 24px));
  height: min(860px, calc(100vh - 24px));
  max-width: none;
  max-height: none;
  padding: 0;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-float);
  background: var(--frk-paper);
  color: var(--frk-ink);
  box-shadow: 0 12px 40px color-mix(in srgb, var(--frk-ink) 28%, transparent);
  overflow: hidden;
}
.previewdlg[open] {
  display: flex;
  flex-direction: column;
}
.previewdlg::backdrop {
  background: color-mix(in srgb, var(--frk-ink) 40%, transparent);
}
.closebtn {
  position: absolute;
  top: 10px;
  right: 14px;
  z-index: 2;
}
/* The preview's own header has its download button at the right: leave the corner to Close. */
.previewdlg :deep(.head) {
  padding-right: 110px;
}
</style>
