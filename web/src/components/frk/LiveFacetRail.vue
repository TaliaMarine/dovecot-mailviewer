<script setup lang="ts">
// The facet rail (05 §5): where the matching mail is, by folder and by attachment. It sits where the folders are
// while a search is on. Each count leaves out the filter it names, so choosing one folder never hides the others.
import { mdiArchiveOutline, mdiBackburger, mdiEyeOffOutline, mdiPaperclip, mdiFolderOutline } from '@mdi/js'
import { hasTerm } from '@/search/terms'
import type { Facets } from '@/composables/useSearch'
import type { IgnoreRule } from '@/composables/useIgnore'

const props = defineProps<{ facets: Facets | null; query: string; loading: boolean; rules: readonly IgnoreRule[]; ignoredView: boolean }>()
const emit = defineEmits<{ toggleFolder: [name: string]; toggleAttachments: []; clear: []; toggleHidden: []; deleteRule: [id: number] }>()

const fmt = (n: number) => n.toLocaleString('en')
const withAttachment = () => hasTerm(props.query, 'has', 'attachment')
</script>

<template>
  <nav class="facets" aria-label="Search filters" :aria-busy="loading ? 'true' : undefined">
    <div class="head">
      <h2>Search</h2>
      <button type="button" class="back" @click="emit('clear')">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiBackburger" /></svg>
        Back to folders
      </button>
    </div>

    <p v-if="facets" class="total tnum" aria-live="polite">{{ fmt(facets.total) }} {{ facets.total === 1 ? 'message matches' : 'messages match' }}</p>

    <section v-if="facets">
      <h3>Folders</h3>
      <ul>
        <li v-for="m in facets.mailboxes" :key="m.name">
          <button
            type="button"
            class="item"
            :aria-pressed="hasTerm(query, 'in', m.name)"
            :title="`${fmt(m.count)} in ${m.name}`"
            @click="emit('toggleFolder', m.name)"
          >
            <svg class="ic" viewBox="0 0 24 24" aria-hidden="true"><path :d="m.special_use === 'archive' ? mdiArchiveOutline : mdiFolderOutline" /></svg>
            <span class="lbl">{{ m.name }}</span>
            <span class="n tnum">{{ fmt(m.count) }}</span>
          </button>
        </li>
        <li v-if="facets.mailboxes.length === 0" class="none">No folder holds these messages.</li>
      </ul>
    </section>

    <section v-if="facets">
      <h3>Attachments</h3>
      <button type="button" class="item" :aria-pressed="withAttachment()" @click="emit('toggleAttachments')">
        <svg class="ic" viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiPaperclip" /></svg>
        <span class="lbl">With attachments</span>
        <span class="n tnum">{{ fmt(facets.attachments.with) }}</span>
      </button>
    </section>

    <section>
      <h3>Hidden mail</h3>
      <button type="button" class="item" :aria-pressed="ignoredView" @click="emit('toggleHidden')">
        <svg class="ic" viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiEyeOffOutline" /></svg>
        <span class="lbl">Ignored</span>
      </button>
    </section>

    <section v-if="rules.length">
      <h3>Ignore rules</h3>
      <ul>
        <li v-for="r in rules" :key="r.id" class="rule">
          <div class="rl">
            <span class="lbl" :title="r.query">{{ r.name }}</span>
            <span class="n tnum">{{ fmt(r.matches) }}</span>
          </div>
          <button type="button" class="del" :aria-label="`Delete the rule ${r.name}`" @click="emit('deleteRule', r.id)">Delete</button>
        </li>
      </ul>
    </section>

    <p class="note">Each count leaves out the filter it names. The server counts; nothing here is guessed.</p>
  </nav>
</template>

<style scoped>
.facets {
  display: flex;
  flex-direction: column;
  gap: 4px;
  height: 100%;
  padding: 12px 8px;
  overflow-y: auto;
  background: var(--frk-frame);
  color: var(--frk-ink);
}
.head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 0 4px;
}
h2 {
  margin: 0;
  font-size: 13px;
  font-weight: 700;
  letter-spacing: 0.02em;
}
h3 {
  margin: 14px 4px 4px;
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0.06em;
  text-transform: uppercase;
  color: var(--frk-ink-muted);
}
.back {
  all: unset;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 4px 6px;
  border-radius: var(--frk-radius-control);
  font-size: 13px;
  color: var(--frk-registered);
  cursor: pointer;
}
.back:hover {
  background: var(--frk-hover);
}
.back:focus-visible,
.item:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.back svg,
.item .ic {
  width: 18px;
  height: 18px;
  fill: currentColor;
  flex: none;
}
.total {
  margin: 4px 4px 0;
  font-size: 13px;
  color: var(--frk-ink-muted);
}
ul {
  list-style: none;
  margin: 0;
  padding: 0;
}
.item {
  all: unset;
  box-sizing: border-box;
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  min-height: 32px;
  padding: 4px 8px;
  border-radius: var(--frk-radius-control);
  cursor: pointer;
  font-size: 14px;
}
.item:hover {
  background: var(--frk-hover);
}
.item[aria-pressed='true'] {
  background: var(--frk-select);
  color: var(--frk-registered);
  font-weight: 600;
}
.lbl {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.n {
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.none,
.note {
  margin: 4px;
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.note {
  margin-top: 16px;
}
.rule {
  padding: 4px 8px;
}
.rl {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 14px;
}
.del {
  all: unset;
  margin: 2px 0 4px;
  font-size: 13px;
  color: var(--frk-registered);
  text-decoration: underline;
  cursor: pointer;
}
.del:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
</style>
