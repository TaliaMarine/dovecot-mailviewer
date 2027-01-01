<script setup lang="ts">
// The bundle of the open message, small, with why (docs/spec/06 §2), and the correction for its sender: "This sender is …".
// A correction wins over the scorer for all that sender's mail at once. It stays in the app.
import { computed, ref, watch } from 'vue'
import { overrideNote, percent, UNSURE, useMessageBundle } from '@/composables/useBundles'
import { describe } from '@/api/problems'

const props = defineProps<{ messageId: string | null; bundles: readonly { name: string; label: string }[] }>()
const emit = defineEmits<{ changed: [] }>()

const state = useMessageBundle()
const editing = ref(false)
const chosen = ref('')
const busy = ref(false)

watch(
  () => props.messageId,
  async (id) => {
    editing.value = false
    await state.load(id)
  },
  { immediate: true },
)

const b = computed(() => state.bundle.value)
const sure = computed(() => (b.value ? percent(b.value.confidence) : 0))
const unsure = computed(() => !!b.value && b.value.source === 'rules' && b.value.confidence < UNSURE)
const why = computed(() => (b.value?.why ?? []).join(', '))

function edit() {
  chosen.value = b.value?.bundle ?? ''
  editing.value = true
}

async function apply() {
  const cur = b.value
  if (!cur?.sender || !chosen.value || busy.value) return
  busy.value = true
  const res = await state.set(cur.sender, chosen.value)
  busy.value = false
  if (!res) return
  editing.value = false
  const label = props.bundles.find((x) => x.name === chosen.value)?.label ?? chosen.value
  await state.load(props.messageId)
  state.note.value = overrideNote(res, label)
  emit('changed')
}

async function reset() {
  const cur = b.value
  if (!cur?.sender || busy.value) return
  busy.value = true
  const res = await state.clear(cur.sender)
  busy.value = false
  if (!res) return
  editing.value = false
  await state.load(props.messageId)
  state.note.value = `The correction for ${res.sender} is gone. ${res.changed.toLocaleString('en')} ${res.changed === 1 ? 'message' : 'messages'} changed.`
  emit('changed')
}
</script>

<template>
  <section v-if="b || state.note.value" class="bundle" aria-label="Bundle">
    <template v-if="b">
      <p class="line">
        <span class="k">Bundle </span>
        <strong class="label">{{ b.label }}</strong>
        <span v-if="b.source === 'override'" class="dim">, as you said for {{ b.sender }}</span>
        <span v-else class="dim tnum">, {{ unsure ? 'not sure' : 'sure' }}: {{ sure }}%</span>
        <span v-if="why && b.source === 'rules'" class="dim"> · {{ why }}</span>
      </p>
      <p v-if="!editing && b.sender" class="actions">
        <button type="button" class="act" @click="edit">{{ b.overridden ? 'Change' : 'This is…' }}</button>
        <button v-if="b.overridden" type="button" class="act" :disabled="busy" @click="reset">Let the rules decide again</button>
      </p>
      <form v-if="editing" class="edit" @submit.prevent="apply" @keydown.esc.stop="editing = false">
        <label for="bundle-choice">All mail from {{ b.sender }} is</label>
        <select id="bundle-choice" v-model="chosen">
          <option v-for="x in bundles" :key="x.name" :value="x.name">{{ x.label }}</option>
        </select>
        <button type="submit" class="act primary" :disabled="busy || !chosen">Apply to this sender</button>
        <button type="button" class="act" @click="editing = false">Cancel</button>
      </form>
    </template>
    <p v-if="state.note.value" class="status" role="status">{{ state.note.value }}</p>
    <p v-if="state.error.value" class="problem" role="alert">{{ describe(state.error.value) }}</p>
  </section>
</template>

<style scoped>
.bundle {
  margin: 6px 0 0;
  font-size: 13px;
  overflow-wrap: anywhere;
}
.line {
  margin: 0;
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 0 4px;
}
.k {
  color: var(--frk-ink-muted);
}
.dim {
  color: var(--frk-ink-muted);
}
.actions,
.edit {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin: 4px 0 0;
}
.edit label {
  color: var(--frk-ink-muted);
}
select {
  min-height: 28px;
  padding: 0 8px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-paper);
  color: var(--frk-ink);
  font: inherit;
  font-size: 13px;
}
select:focus-visible,
.act:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 1px;
}
.act {
  min-height: 28px;
  padding: 0 10px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-paper);
  color: var(--frk-ink);
  font: inherit;
  font-size: 13px;
  cursor: pointer;
}
.act:hover:not(:disabled) {
  background: var(--frk-hover);
}
.act:disabled {
  opacity: 0.5;
  cursor: default;
}
.act.primary {
  border-color: var(--frk-registered);
  background: var(--frk-registered);
  color: var(--frk-on-accent);
}
.status {
  margin: 4px 0 0;
  color: var(--frk-ink-muted);
}
.problem {
  margin: 6px 0 0;
  padding: 4px 8px;
  color: var(--frk-franked);
  border: 1px solid var(--frk-franked);
  border-radius: var(--frk-radius-control);
}
</style>
