<script setup lang="ts">
// Writing a selection to a file (docs/spec/09). The selection is always a search, a tag or a list of messages: there is no
// export of the whole mailbox.
import { ref, useId } from 'vue'
import { ATTACHMENT_LAYOUTS, EXPORT_FORMATS, type AttachmentLayout, type Export, type ExportFormat, type useExports } from '@/composables/useExports'
import type { Selection } from '@/composables/useTags'

const props = defineProps<{ exports: ReturnType<typeof useExports> }>()
const emit = defineEmits<{ started: [item: Export] }>()

const dialog = ref<HTMLDialogElement>()
const titleId = useId()
const label = ref('')
const selection = ref<Selection>({})
const format = ref<ExportFormat>('eml-zip')
const layout = ref<AttachmentLayout>('flat')
const busy = ref(false)

/** Opens the dialog for a selection, described in words ("the 1,204 messages that match this search"). */
function show(target: { label: string; selection: Selection; format?: ExportFormat }) {
  label.value = target.label
  selection.value = target.selection
  if (target.format) format.value = target.format
  props.exports.clearError()
  dialog.value?.showModal()
}

async function start() {
  busy.value = true
  const options = format.value === 'attachments-zip' ? { layout: layout.value } : undefined
  const made = await props.exports.create(selection.value, format.value, options)
  busy.value = false
  if (made) {
    dialog.value?.close()
    emit('started', made)
  }
}

defineExpose({ show })
</script>

<template>
  <dialog ref="dialog" class="exportdlg" :aria-labelledby="titleId" aria-modal="true">
    <form @submit.prevent="start">
      <h2 :id="titleId">Export {{ label }}</h2>
      <fieldset>
        <legend class="sr-only">Format</legend>
        <label v-for="f in EXPORT_FORMATS" :key="f.id" class="choice">
          <input v-model="format" type="radio" name="format" :value="f.id" />
          <span class="t">{{ f.label }}</span>
          <span class="h">{{ f.hint }}</span>
        </label>
      </fieldset>
      <fieldset v-if="format === 'attachments-zip'" class="layout">
        <legend>Layout of the zip</legend>
        <label v-for="l in ATTACHMENT_LAYOUTS" :key="l.id" class="choice">
          <input v-model="layout" type="radio" name="layout" :value="l.id" />
          <span class="t">{{ l.label }}</span>
          <span class="h">{{ l.hint }}</span>
        </label>
      </fieldset>
      <p class="hint">The messages are fetched from your mail server again, so a big selection takes a while. The file is kept for three days; it appears in the sidebar when it is ready.</p>
      <p v-if="exports.error.value" class="problem" role="alert">{{ exports.error.value.detail || 'The export could not be started.' }}</p>
      <div class="actions">
        <button type="button" class="btn" @click="dialog?.close()">Cancel</button>
        <button type="submit" class="btn primary" :disabled="busy">Start the export</button>
      </div>
    </form>
  </dialog>
</template>

<style scoped>
.exportdlg {
  width: min(520px, calc(100vw - 32px));
  padding: 20px 22px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-float);
  background: var(--frk-paper);
  color: var(--frk-ink);
  box-shadow: 0 12px 40px color-mix(in srgb, var(--frk-ink) 22%, transparent);
}
.exportdlg::backdrop {
  background: color-mix(in srgb, var(--frk-ink) 35%, transparent);
}
h2 {
  margin: 0 0 10px;
  font-size: 18px;
}
fieldset {
  margin: 0;
  padding: 0;
  border: 0;
  display: grid;
  gap: 8px;
}
.layout {
  margin-top: 12px;
}
.layout legend {
  margin-bottom: 6px;
  padding: 0;
  font-size: 13px;
  font-weight: 600;
  color: var(--frk-ink-muted);
}
.choice {
  display: grid;
  grid-template-columns: auto 1fr;
  column-gap: 8px;
  align-items: start;
  padding: 8px 10px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  cursor: pointer;
}
.choice:has(input:checked) {
  border-color: var(--frk-registered);
  background: var(--frk-select);
}
.choice input {
  margin-top: 3px;
}
.t {
  font-size: 14px;
  font-weight: 600;
}
.h {
  grid-column: 2;
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.hint {
  margin: 10px 0 0;
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.problem {
  margin: 10px 0 0;
  padding: 8px 10px;
  color: var(--frk-franked);
  border: 1px solid var(--frk-franked);
  border-radius: var(--frk-radius-control);
  font-size: 14px;
}
.actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 16px;
}
.btn {
  min-height: 36px;
  padding: 0 14px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-paper);
  color: var(--frk-ink);
  font: inherit;
  cursor: pointer;
}
.btn:hover:not(:disabled) {
  background: var(--frk-hover);
}
.btn:disabled {
  opacity: 0.5;
  cursor: default;
}
.btn.primary {
  border-color: var(--frk-registered);
  background: var(--frk-registered);
  color: var(--frk-on-accent);
}
.btn:focus-visible,
.choice:has(input:focus-visible) {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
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
