<script setup lang="ts">
// Tokenises the query language into chips (12 §4). Prototype subset: chips toggle negation on click,
// Backspace on an empty field removes the last chip, and the autocomplete shows live counts.
import { computed, ref, useId } from 'vue'
import { mdiClose, mdiMagnify } from '@mdi/js'
import { useMailStore } from '@/stores/mail'
import { BUNDLES, CHIP_KEYS, MAILBOXES, chipText, parseToken, runQuery, type Chip } from '@/prototype/data'

const store = useMailStore()
const input = ref<HTMLInputElement>()
const draft = ref('')
const focused = ref(false)
const active = ref(0)
const composing = ref(false)
const listId = useId()

defineExpose({ focus: () => input.value?.focus() })

const KEY_HINTS: Record<string, string> = {
  from: 'sender name or address',
  has: 'attachment or file type',
  date: 'year or month, e.g. 2025-03',
  is: 'unread or read',
  bundle: 'human, receipts …',
  in: 'mailbox',
  tag: 'your tags',
}

const senders = computed(() => {
  const counts = new Map<string, number>()
  for (const m of store.all) counts.set(m.fromEmail, (counts.get(m.fromEmail) ?? 0) + 1)
  return [...counts].sort((a, b) => b[1] - a[1]).slice(0, 12).map(([e]) => e)
})

function valuesFor(key: string): string[] {
  switch (key) {
    case 'bundle':
      return BUNDLES.map((b) => b.key)
    case 'in':
      return MAILBOXES.map((m) => m.toLowerCase())
    case 'has':
      return ['attachment', 'pdf', 'docx', 'xlsx', 'zip']
    case 'is':
      return ['unread', 'read']
    case 'date':
      return Array.from({ length: 15 }, (_, i) => String(2026 - i))
    case 'from':
      return senders.value
    case 'tag':
      return ['2025-taxes']
    default:
      return []
  }
}

interface Suggestion {
  id: string
  label: string
  hint: string
  /** Text that replaces the word being typed. */
  insert: string
  count?: number
  complete: boolean
}

const lastWord = computed(() => draft.value.split(/\s+/).pop() ?? '')

/** A word like `bundle:` or `from:ac` is a filter being typed, not text to search for. */
const TOKEN_START = new RegExp(`^-?(${CHIP_KEYS.join('|')}):`, 'i')

/** The draft without the filter currently being typed. This is what searches live. */
function freeText(): string {
  const words = draft.value.split(/\s+/).filter(Boolean)
  const endsWithSpace = /\s$/.test(draft.value)
  if (!endsWithSpace && words.length && TOKEN_START.test(words[words.length - 1]!)) words.pop()
  return words.join(' ')
}

const suggestions = computed<Suggestion[]>(() => {
  const word = lastWord.value.replace(/^-/, '')
  const neg = lastWord.value.startsWith('-') ? '-' : ''
  if (!word) return []
  const colon = word.indexOf(':')
  if (colon < 0) {
    return CHIP_KEYS.filter((k) => k.startsWith(word.toLowerCase()) && k !== word.toLowerCase())
      .map((k) => ({ id: k, label: `${k}:`, hint: KEY_HINTS[k] ?? '', insert: `${neg}${k}:`, complete: false }))
  }
  const key = word.slice(0, colon).toLowerCase()
  const part = word.slice(colon + 1).toLowerCase()
  return valuesFor(key)
    .filter((v) => v.toLowerCase().includes(part))
    .slice(0, 8)
    .map((v) => {
      const chip: Chip = { key, value: v, negate: neg === '-' }
      return {
        id: `${key}:${v}`,
        label: `${key}:${v}`,
        hint: '',
        insert: chipText(chip),
        count: runQuery(store.all, [...store.chips, chip], freeText(), store.isRead).length,
        complete: true,
      }
    })
})

const open = computed(() => focused.value && suggestions.value.length > 0)

function addChip(c: Chip) {
  if (!store.chips.some((x) => x.key === c.key && x.value === c.value && x.negate === c.negate)) store.chips = [...store.chips, c]
}

/** Move complete `key:value` words into chips and keep the rest as free text. */
function commit(finalWord: boolean) {
  const words = draft.value.split(/\s+/)
  const tail = finalWord ? '' : (words.pop() ?? '')
  const rest: string[] = []
  for (const w of words) {
    const chip = w ? parseToken(w) : null
    if (chip) addChip(chip)
    else if (w) rest.push(w)
  }
  draft.value = rest.concat(tail ? [tail] : []).join(' ') + (tail || rest.length === 0 ? '' : ' ')
  store.text = freeText()
}

function onInput() {
  if (composing.value) return
  // A trailing space finishes the previous word.
  if (/\s$/.test(draft.value)) commit(false)
  else store.text = freeText()
  active.value = 0
}

function accept(s: Suggestion) {
  const words = draft.value.split(/\s+/)
  words[words.length - 1] = s.insert
  draft.value = words.join(' ') + (s.complete ? ' ' : '')
  if (s.complete) commit(false)
  else store.text = freeText()
  input.value?.focus()
}

function onKeydown(e: KeyboardEvent) {
  if (e.isComposing || composing.value) return // IME-safe: Enter confirms the composition, not the query
  if (e.key === 'ArrowDown' && open.value) {
    active.value = (active.value + 1) % suggestions.value.length
    e.preventDefault()
  } else if (e.key === 'ArrowUp' && open.value) {
    active.value = (active.value - 1 + suggestions.value.length) % suggestions.value.length
    e.preventDefault()
  } else if ((e.key === 'Enter' || e.key === 'Tab') && open.value) {
    const s = suggestions.value[active.value]
    if (s) {
      accept(s)
      e.preventDefault()
    }
  } else if (e.key === 'Enter') {
    commit(true)
  } else if (e.key === 'Escape') {
    if (draft.value) draft.value = ''
    else input.value?.blur()
    store.text = freeText()
  } else if (e.key === 'Backspace' && draft.value === '' && store.chips.length) {
    store.chips = store.chips.slice(0, -1)
  }
}

function toggleNegate(i: number) {
  store.chips = store.chips.map((c, j) => (j === i ? { ...c, negate: !c.negate } : c))
}
function remove(i: number) {
  store.chips = store.chips.filter((_, j) => j !== i)
  input.value?.focus()
}
function clearAll() {
  draft.value = ''
  store.clearQuery()
  input.value?.focus()
}
</script>

<template>
  <div class="qbar" :class="{ focused }" role="search">
    <svg class="mag" viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiMagnify" /></svg>
    <ul class="chips" aria-label="Active filters">
      <li v-for="(c, i) in store.chips" :key="chipText(c)">
        <span class="chip" :class="{ neg: c.negate }">
          <button
            class="chip-body"
            type="button"
            :aria-label="`${chipText(c)}. ${c.negate ? 'Excluded' : 'Included'}. Press to ${c.negate ? 'include' : 'exclude'}.`"
            @click="toggleNegate(i)"
          >
            <span class="k">{{ c.negate ? '−' : '' }}{{ c.key }}</span><span class="v">{{ c.value }}</span>
          </button>
          <button class="chip-x" type="button" :aria-label="`Remove ${chipText(c)}`" @click="remove(i)">
            <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiClose" /></svg>
          </button>
        </span>
      </li>
    </ul>
    <input
      ref="input"
      v-model="draft"
      class="field"
      type="text"
      role="combobox"
      autocomplete="off"
      spellcheck="false"
      :aria-expanded="open"
      :aria-controls="listId"
      :aria-activedescendant="open ? `${listId}-${active}` : undefined"
      aria-label="Search mail"
      :placeholder="store.chips.length ? '' : 'Search mail, or try from:acme has:pdf date:2025'"
      @input="onInput"
      @keydown="onKeydown"
      @focus="focused = true"
      @blur="focused = false"
      @compositionstart="composing = true"
      @compositionend="composing = false; onInput()"
    />
    <button v-if="store.hasQuery" class="clear" type="button" aria-label="Clear search" @click="clearAll">
      <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiClose" /></svg>
    </button>
    <ul v-show="open" :id="listId" class="suggest" role="listbox" aria-label="Suggestions">
      <!-- mousedown, not click: the input must not lose focus before the choice lands -->
      <li
        v-for="(s, i) in suggestions"
        :id="`${listId}-${i}`"
        :key="s.id"
        role="option"
        :aria-selected="i === active"
        :class="{ on: i === active }"
        @mousedown.prevent="accept(s)"
        @mousemove="active = i"
      >
        <span class="lab">{{ s.label }}</span>
        <span v-if="s.hint" class="hint">{{ s.hint }}</span>
        <span v-if="s.count != null" class="cnt tnum">{{ s.count.toLocaleString('en') }}</span>
      </li>
    </ul>
  </div>
</template>

<style scoped>
.qbar {
  position: relative;
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
  min-height: 36px;
  padding: 3px 6px 3px 10px;
  background: var(--frk-paper);
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  transition: border-color 150ms var(--frk-ease);
}
.qbar:hover {
  border-color: color-mix(in srgb, var(--frk-ink) 28%, transparent);
}
.qbar.focused {
  border-color: var(--frk-registered);
  outline: 2px solid color-mix(in srgb, var(--frk-registered) 35%, transparent);
  outline-offset: 0;
}
svg {
  width: 18px;
  height: 18px;
  fill: currentColor;
  flex: none;
}
.mag {
  color: var(--frk-ink-muted);
}
.chips {
  display: contents;
  list-style: none;
  margin: 0;
  padding: 0;
}
.chip {
  display: inline-flex;
  align-items: center;
  height: 24px;
  border-radius: var(--frk-radius-control);
  background: var(--frk-select);
  color: var(--frk-registered);
  font-family: var(--frk-mono);
  font-size: 12.5px;
  white-space: nowrap;
}
.chip.neg {
  background: color-mix(in srgb, var(--frk-franked) 12%, transparent);
  color: var(--frk-franked);
}
.chip.neg .v {
  text-decoration: line-through;
}
.chip button {
  all: unset;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  height: 100%;
}
.chip-body {
  padding: 0 4px 0 8px;
  gap: 1px;
  border-radius: var(--frk-radius-control) 0 0 var(--frk-radius-control);
}
.chip-body .k {
  opacity: 0.75;
}
.chip-body .k::after {
  content: ':';
}
.chip-x {
  padding: 0 4px;
  border-radius: 0 var(--frk-radius-control) var(--frk-radius-control) 0;
}
.chip-x svg {
  width: 14px;
  height: 14px;
}
.chip button:hover {
  background: color-mix(in srgb, currentColor 14%, transparent);
}
.chip button:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 1px;
}
.field {
  flex: 1;
  min-width: 140px;
  height: 28px;
  border: 0;
  outline: 0;
  background: transparent;
  color: var(--frk-ink);
  font: inherit;
}
.field::placeholder {
  color: var(--frk-ink-muted);
}
.clear {
  all: unset;
  cursor: pointer;
  display: grid;
  place-items: center;
  width: 28px;
  height: 28px;
  border-radius: var(--frk-radius-control);
  color: var(--frk-ink-muted);
}
.clear:hover {
  background: var(--frk-hover);
}
.suggest {
  position: absolute;
  top: calc(100% + 4px);
  left: 0;
  right: 0;
  z-index: 20;
  margin: 0;
  padding: 4px;
  list-style: none;
  background: var(--frk-paper);
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-float);
  /* Floating surfaces are the only elevated ones: tinted, not a grey blur (12 §1.1). */
  box-shadow: 0 6px 20px color-mix(in srgb, var(--frk-registered) 16%, transparent);
}
.suggest li {
  display: flex;
  align-items: baseline;
  gap: 12px;
  padding: 6px 10px;
  border-radius: var(--frk-radius-control);
  cursor: pointer;
}
.suggest li.on {
  background: var(--frk-select);
}
.lab {
  font-family: var(--frk-mono);
  font-size: 13px;
}
.hint {
  color: var(--frk-ink-muted);
  font-size: 12px;
}
.cnt {
  margin-left: auto;
  color: var(--frk-ink-muted);
  font-size: 12px;
}
</style>
