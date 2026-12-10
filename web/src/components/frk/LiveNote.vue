<script setup lang="ts">
// The private note on the open message (docs/spec/06 §1). It stays in the app and is found with note: or has:note.
import { nextTick, ref, watch } from 'vue'
import { useNotes } from '@/composables/useNotes'

const props = defineProps<{ messageId: string | null }>()
const emit = defineEmits<{ changed: [] }>()

const notes = useNotes()
const editing = ref(false)
const draft = ref('')
const area = ref<HTMLTextAreaElement>()
const saved = ref(false)

watch(
  () => props.messageId,
  async (id) => {
    editing.value = false
    saved.value = false
    await notes.load(id)
  },
  { immediate: true },
)

async function edit() {
  draft.value = notes.note.value?.text ?? ''
  editing.value = true
  await nextTick()
  area.value?.focus()
}

async function save() {
  if (!props.messageId || !draft.value.trim()) return
  if (await notes.save(props.messageId, draft.value)) {
    editing.value = false
    saved.value = true
    emit('changed')
  }
}

async function remove() {
  if (!props.messageId) return
  if (await notes.remove(props.messageId)) {
    editing.value = false
    saved.value = false
    emit('changed')
  }
}
</script>

<template>
  <section v-if="messageId" class="note" aria-label="Your note">
    <template v-if="editing">
      <label class="lbl" for="note-text">Your note <span class="priv">(private: it stays in this app)</span></label>
      <textarea id="note-text" ref="area" v-model="draft" rows="4" maxlength="20000" @keydown.ctrl.enter.prevent="save" @keydown.meta.enter.prevent="save" />
      <div class="actions">
        <button type="button" class="btn primary" :disabled="!draft.trim()" @click="save">Save the note</button>
        <button type="button" class="btn" @click="editing = false">Cancel</button>
        <button v-if="notes.note.value" type="button" class="btn" @click="remove">Delete the note</button>
      </div>
    </template>
    <template v-else-if="notes.note.value">
      <p class="lbl">Your note <span class="priv">(private)</span></p>
      <p class="text">{{ notes.note.value.text }}</p>
      <button type="button" class="btn" @click="edit">Edit the note</button>
    </template>
    <button v-else-if="!notes.loading.value" type="button" class="btn add" @click="edit">Add a note…</button>
    <p v-if="saved && !editing" class="status" role="status">Saved.</p>
    <p v-if="notes.error.value" class="problem" role="alert">{{ notes.error.value.detail || 'The note could not be saved.' }}</p>
  </section>
</template>

<style scoped>
.note {
  margin: 8px 0 0;
  padding: 10px 12px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: color-mix(in srgb, var(--frk-pending) 8%, var(--frk-paper));
  font-size: 14px;
}
.lbl {
  display: block;
  margin: 0 0 4px;
  font-size: 12px;
  font-weight: 600;
}
.priv {
  font-weight: 400;
  color: var(--frk-ink-muted);
}
.text {
  margin: 0 0 8px;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
textarea {
  width: 100%;
  box-sizing: border-box;
  padding: 8px 10px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-paper);
  color: var(--frk-ink);
  font: inherit;
  resize: vertical;
}
textarea:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 1px;
}
.actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 8px;
}
.btn {
  min-height: 30px;
  padding: 0 12px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-paper);
  color: var(--frk-ink);
  font: inherit;
  font-size: 13px;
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
.btn:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.status {
  margin: 6px 0 0;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.problem {
  margin: 8px 0 0;
  padding: 6px 8px;
  color: var(--frk-franked);
  border: 1px solid var(--frk-franked);
  border-radius: var(--frk-radius-control);
  font-size: 13px;
}
</style>
