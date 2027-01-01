<script setup lang="ts">
// The command palette (docs/spec/12 §7, 20 P3). Ctrl or ⌘ + K opens it. Type a line that selects messages and then does things to
// them, each step after a ›  (or " > "):   from:acme › tag Invoices › case Bookkeeping
// Enter shows what it would do and how many messages change; Enter again does it, and one Undo takes all of it back. Each step and
// each count is announced. It can be used with the keyboard alone.
import { computed, nextTick, ref, useId, watch } from 'vue'
import { completions, describeAction, parseChain, VERB_HELP } from '@/palette/chain'
import { applyAll, ChainError, stageAll, undoAll, type StagedStep } from '@/palette/run'

const props = defineProps<{ tags: readonly string[]; cases: readonly string[]; screenQuery: string }>()
const emit = defineEmits<{ command: [id: string]; applied: []; search: [query: string] }>()

const COMMANDS = [
  { id: 'tag', label: 'Tag these…', hint: 'the messages of the search on the screen' },
  { id: 'case', label: 'Put these in a case…', hint: 'the messages of the search on the screen' },
  { id: 'export', label: 'Export these…', hint: 'EML, MBOX, CSV, JSON' },
  { id: 'rule', label: 'Make a rule from this search…', hint: 'tag or collect new mail automatically' },
  { id: 'rules', label: 'Rules…', hint: 'see and change your rules' },
  { id: 'tags', label: 'Manage tags…', hint: 'rename, recolour, delete' },
  { id: 'lens', label: 'Save this search as a lens…', hint: '' },
] as const

const dialog = ref<HTMLDialogElement>()
const input = ref<HTMLInputElement>()
const titleId = useId()
const listId = useId()
const text = ref('')
const active = ref(0)
const phase = ref<'edit' | 'preview' | 'done'>('edit')
const steps = ref<StagedStep[]>([])
const busy = ref(false)
const failure = ref('')
const announce = ref('')
const fmt = (n: number) => n.toLocaleString('en')

const known = computed(() => ({ tags: props.tags, cases: props.cases }))
const chain = computed(() => parseChain(text.value, known.value, props.screenQuery))
const isChain = computed(() => /[›]| > /.test(text.value) || VERB_HELP.some((v) => text.value.trim().toLowerCase().startsWith(v.verb + ' ')))

type Option = { key: string; label: string; detail?: string; pick: () => void }
const options = computed<Option[]>(() => {
  if (phase.value !== 'edit') return []
  const line = text.value
  const comps = completions(line, known.value).filter((c) => c.text.trim() !== line.trim())
  if (comps.length) return comps.map((c) => ({ key: c.text, label: c.label, detail: c.detail, pick: () => setText(c.text) }))
  if (isChain.value) return []
  const typed = line.trim().toLowerCase()
  return COMMANDS.filter((c) => !typed || c.label.toLowerCase().includes(typed) || c.id.includes(typed)).map((c) => ({
    key: c.id, label: c.label, detail: c.hint, pick: () => run(c.id),
  }))
})

watch(text, () => {
  phase.value = 'edit'
  steps.value = []
  failure.value = ''
  active.value = 0
})

function setText(t: string) {
  text.value = t
  void nextTick(() => input.value?.setSelectionRange(t.length, t.length))
}
function run(id: string) {
  dialog.value?.close()
  emit('command', id)
}

async function show(prefill = '') {
  text.value = prefill
  phase.value = 'edit'
  steps.value = []
  failure.value = ''
  announce.value = 'Command palette. Type a command, or a search, then › and actions such as tag or case.'
  dialog.value?.showModal()
  await nextTick()
  input.value?.focus()
}

const summary = computed<string[]>(() => {
  if (phase.value === 'edit') return []
  return steps.value.map((s, i) => {
    const n = phase.value === 'done' ? s.batch.changed : s.batch.would_change
    return `Step ${i + 2}: ${describeAction(s.action)}: ${fmt(n)} of ${fmt(s.batch.matched)} ${s.batch.matched === 1 ? 'message' : 'messages'} ${phase.value === 'done' ? 'changed' : 'would change'}.`
  })
})

async function enter() {
  if (busy.value) return
  if (phase.value === 'edit') {
    const o = options.value[active.value]
    if (o) return o.pick()
    const c = chain.value
    if (c.problems.length) {
      failure.value = c.problems[0]!
      announce.value = failure.value
      return
    }
    busy.value = true
    failure.value = ''
    try {
      steps.value = await stageAll(c)
      phase.value = 'preview'
      const first = steps.value[0]!.batch.matched
      announce.value = `Step 1: select ${c.query}: ${fmt(first)} messages. ${summary.value.join(' ')} Press Enter to do it, or change the line.`
    } catch (e) {
      failure.value = e instanceof ChainError ? e.message : 'That did not work.'
      announce.value = failure.value
    } finally {
      busy.value = false
    }
    return
  }
  if (phase.value === 'preview') {
    busy.value = true
    try {
      steps.value = await applyAll(steps.value)
      phase.value = 'done'
      announce.value = `Done. ${summary.value.join(' ')}`
      emit('applied')
    } catch (e) {
      failure.value = e instanceof ChainError ? e.message : 'That did not work. Nothing was changed.'
      announce.value = failure.value
      phase.value = 'edit'
    } finally {
      busy.value = false
    }
  }
}

async function undo() {
  if (phase.value !== 'done' || busy.value) return
  busy.value = true
  try {
    await undoAll(steps.value)
    announce.value = 'Undone.'
    phase.value = 'edit'
    steps.value = []
    text.value = ''
    emit('applied')
  } catch (e) {
    failure.value = e instanceof ChainError ? e.message : 'Undo did not work.'
  } finally {
    busy.value = false
  }
}

function onKey(e: KeyboardEvent) {
  const n = options.value.length
  if (e.key === 'ArrowDown' && n) {
    active.value = (active.value + 1) % n
    e.preventDefault()
  } else if (e.key === 'ArrowUp' && n) {
    active.value = (active.value - 1 + n) % n
    e.preventDefault()
  } else if (e.key === 'Tab' && n && phase.value === 'edit' && !e.shiftKey) {
    options.value[active.value]?.pick()
    e.preventDefault()
  } else if (e.key === 'Enter') {
    e.preventDefault()
    void enter()
  } else if (e.key === 'z' && (e.ctrlKey || e.metaKey) && phase.value === 'done') {
    e.preventDefault()
    void undo()
  }
}

defineExpose({ show })
</script>

<template>
  <dialog ref="dialog" class="pal" :aria-labelledby="titleId" aria-modal="true" @close="phase = 'edit'">
    <h2 :id="titleId" class="sr-only">Command palette</h2>
    <input
      ref="input"
      v-model="text"
      class="box"
      type="text"
      role="combobox"
      aria-autocomplete="list"
      :aria-expanded="options.length > 0"
      :aria-controls="listId"
      :aria-activedescendant="options.length ? `${listId}-${active}` : undefined"
      aria-label="Command or search"
      placeholder="from:acme › tag Invoices › case Bookkeeping"
      autocomplete="off"
      spellcheck="false"
      :disabled="busy"
      @keydown="onKey"
    />
    <ul :id="listId" class="opts" role="listbox" aria-label="Suggestions">
      <li v-for="(o, i) in options" :id="`${listId}-${i}`" :key="o.key" role="option" :aria-selected="i === active" :class="{ on: i === active }" @mousedown.prevent="o.pick()">
        <span class="lab">{{ o.label }}</span><span v-if="o.detail" class="det">{{ o.detail }}</span>
      </li>
    </ul>

    <div v-if="phase !== 'edit'" class="result">
      <p class="lead">
        <template v-if="phase === 'preview'">Select <code>{{ chain.query }}</code>: {{ fmt(steps[0]?.batch.matched ?? 0) }} {{ steps[0]?.batch.matched === 1 ? 'message' : 'messages' }}.</template>
        <template v-else>Done.</template>
      </p>
      <ol><li v-for="s in summary" :key="s">{{ s }}</li></ol>
      <p v-if="phase === 'preview'" class="hint">Press Enter to do this. Change the line to start again. Nothing is written to your mail server.</p>
      <p v-else class="hint"><button type="button" class="link" @click="undo">Undo all of it</button> (or Ctrl Z). It can be undone for 24 hours from the notices and the batch list.</p>
    </div>
    <p v-else-if="failure" class="problem" role="alert">{{ failure }}</p>
    <p v-else-if="isChain && chain.problems.length && text.trim()" class="hint">{{ chain.problems[0] }}</p>
    <p v-else-if="!text.trim()" class="hint">Enter runs a command. To change many messages at once, write a search, then › and an action: tag, untag, case, uncase.</p>

    <p class="sr-only" role="status" aria-live="polite">{{ announce }}</p>
  </dialog>
</template>

<style scoped>
.pal {
  width: min(640px, calc(100vw - 32px));
  margin-top: 12vh;
  padding: 12px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-float);
  background: var(--frk-paper);
  color: var(--frk-ink);
  box-shadow: 0 12px 40px color-mix(in srgb, var(--frk-ink) 28%, transparent);
}
.pal::backdrop {
  background: color-mix(in srgb, var(--frk-ink) 35%, transparent);
}
.box {
  box-sizing: border-box;
  width: 100%;
  min-height: 42px;
  padding: 0 12px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-paper);
  color: var(--frk-ink);
  font: inherit;
  font-size: 16px;
}
.box:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 1px;
}
.opts {
  list-style: none;
  margin: 6px 0 0;
  padding: 0;
  max-height: 40dvh;
  overflow: auto;
}
.opts li {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  padding: 7px 10px;
  border-radius: var(--frk-radius-control);
  cursor: pointer;
}
.opts li.on,
.opts li:hover {
  background: var(--frk-select);
}
.det {
  color: var(--frk-ink-muted);
  font-size: 13px;
}
.result {
  margin-top: 10px;
  padding: 8px 10px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: color-mix(in srgb, var(--frk-ink) 3%, var(--frk-paper));
  font-size: 14px;
}
.result ol {
  margin: 4px 0;
  padding-left: 20px;
}
.lead {
  margin: 0;
}
.hint {
  margin: 8px 2px 0;
  font-size: 13px;
  color: var(--frk-ink-muted);
}
code {
  font-family: var(--frk-font-mono, monospace);
  font-size: 13px;
}
.link {
  all: unset;
  cursor: pointer;
  color: var(--frk-registered);
  text-decoration: underline;
}
.link:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.problem {
  margin: 8px 0 0;
  padding: 8px 10px;
  color: var(--frk-franked);
  border: 1px solid var(--frk-franked);
  border-radius: var(--frk-radius-control);
  font-size: 14px;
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
