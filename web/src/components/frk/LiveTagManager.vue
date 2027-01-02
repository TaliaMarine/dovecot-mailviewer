<script setup lang="ts">
// Managing the person's tags (docs/spec/06 §1): rename one, give it one of the theme's ten hues, or delete it. Deleting takes it off
// every message and cannot be undone, so it asks first and says how many messages it is on.
import { nextTick, ref, useId, watch } from 'vue'
import { TAG_COLORS, tagColor, type Tag, type useTags } from '@/composables/useTags'

const props = defineProps<{ tags: ReturnType<typeof useTags> }>()
const emit = defineEmits<{ changed: [] }>()

const dialog = ref<HTMLDialogElement>()
const titleId = useId()
const names = ref<Record<number, string>>({})
const confirming = ref<number | null>(null)
const fmt = (n: number) => n.toLocaleString('en')

// A name field is filled once for each tag, as the tag is first seen, and never again: reading the list again while someone is
// typing must not take their text away.
watch(
  () => props.tags.tags.value,
  (list) => {
    for (const t of list) if (!(t.id in names.value)) names.value[t.id] = t.name
  },
  { immediate: true },
)

async function show() {
  props.tags.clearError()
  confirming.value = null
  names.value = {}
  for (const t of props.tags.tags.value) names.value[t.id] = t.name
  dialog.value?.showModal()
  await props.tags.load()
}

/** Commits the name in a field. It compares with the tag as it is now, and only one rename runs at a time. */
let renaming = false
async function rename(id: number) {
  const current = props.tags.tags.value.find((x) => x.id === id)
  const name = (names.value[id] ?? '').trim()
  if (!current || renaming || name === current.name) return
  renaming = true
  try {
    const made = await props.tags.update(id, { name })
    if (made) {
      names.value[id] = made.name
      emit('changed')
    } else names.value[id] = current.name
  } finally {
    renaming = false
  }
}

async function recolor(t: Tag, color: string) {
  if (await props.tags.update(t.id, { color })) emit('changed')
}

async function destroy(t: Tag) {
  if (await props.tags.remove(t.id)) emit('changed')
  confirming.value = null
  await nextTick()
}

defineExpose({ show })
</script>

<template>
  <dialog ref="dialog" class="mgr" :aria-labelledby="titleId" aria-modal="true">
    <h2 :id="titleId">Your tags</h2>
    <p v-if="!tags.tags.value.length" class="empty">No tags yet. Tag the results of a search to make the first.</p>
    <ul v-else class="list">
      <li v-for="t in tags.tags.value" :key="t.id" class="row">
        <span class="dot" :style="{ background: tagColor(t.color) ?? 'var(--frk-ink-muted)' }" aria-hidden="true" />
        <label class="name">
          <span class="sr-only">Name of the tag “{{ t.name }}”</span>
          <input v-model="names[t.id]" type="text" maxlength="128" autocomplete="off" @change="rename(t.id)" @keydown.enter.prevent="rename(t.id)" />
        </label>
        <label class="hue">
          <span class="sr-only">Colour of “{{ t.name }}”</span>
          <select :value="t.color ?? ''" @change="recolor(t, ($event.target as HTMLSelectElement).value)">
            <option value="">No colour</option>
            <option v-for="c in TAG_COLORS" :key="c.id" :value="c.id">{{ c.label }}</option>
          </select>
        </label>
        <span class="n tnum">{{ fmt(t.count) }}</span>
        <template v-if="confirming === t.id">
          <button type="button" class="btn danger" @click="destroy(t)">Delete it from {{ fmt(t.count) }} {{ t.count === 1 ? 'message' : 'messages' }}</button>
          <button type="button" class="btn" @click="confirming = null">Keep</button>
        </template>
        <button v-else type="button" class="btn" :aria-label="`Delete the tag “${t.name}”`" @click="confirming = t.id">Delete</button>
      </li>
    </ul>
    <p v-if="confirming !== null" class="warn" role="status">Deleting a tag takes it off every message. That cannot be undone.</p>
    <p v-if="tags.error.value" class="problem" role="alert">{{ tags.error.value.detail || 'That did not work.' }}</p>
    <div class="actions">
      <button type="button" class="btn primary" @click="dialog?.close()">Done</button>
    </div>
  </dialog>
</template>

<style scoped>
.mgr {
  width: min(640px, calc(100vw - 32px));
  padding: 20px 22px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-float);
  background: var(--frk-paper);
  color: var(--frk-ink);
  box-shadow: 0 12px 40px color-mix(in srgb, var(--frk-ink) 22%, transparent);
}
.mgr::backdrop {
  background: color-mix(in srgb, var(--frk-ink) 35%, transparent);
}
h2 {
  margin: 0 0 10px;
  font-size: 18px;
}
.empty {
  color: var(--frk-ink-muted);
  font-size: 14px;
}
.list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  gap: 6px;
  max-height: 55vh;
  overflow: auto;
}
.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.dot {
  flex: none;
  width: 12px;
  height: 12px;
  border-radius: 50%;
}
.name {
  flex: 1 1 160px;
  min-width: 0;
}
.name input,
.hue select {
  width: 100%;
  min-height: 32px;
  padding: 0 8px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-paper);
  color: var(--frk-ink);
  font: inherit;
}
.name input:focus-visible,
.hue select:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 1px;
}
.hue {
  flex: 0 1 130px;
}
.n {
  flex: none;
  min-width: 36px;
  text-align: right;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.btn {
  min-height: 32px;
  padding: 0 12px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-paper);
  color: var(--frk-ink);
  font: inherit;
  font-size: 13px;
  cursor: pointer;
}
.btn:hover {
  background: var(--frk-hover);
}
.btn:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.btn.danger {
  border-color: var(--frk-franked);
  color: var(--frk-franked);
}
.btn.primary {
  border-color: var(--frk-registered);
  background: var(--frk-registered);
  color: var(--frk-on-accent);
}
.warn {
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
  margin-top: 16px;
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
