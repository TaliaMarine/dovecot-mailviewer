<script setup lang="ts">
// Text shown as text: in a monospace <pre> whose content is a text node (never HTML), or, for CSV and TSV, a plain table of the
// first rows. Nothing in a cell is ever a link or a formula.
import { computed, ref } from 'vue'
import { parseDelimited } from '@/preview/fetching'
import { TABLE_COLUMNS, TABLE_ROWS } from '@/preview/kinds'

const props = defineProps<{
  text: string
  /** The text goes on past what is shown. */
  truncated?: boolean
  delimiter?: ',' | '\t'
  label: string
}>()

const wrap = ref(false)
const asText = ref(false)
const table = computed(() => (props.delimiter && !asText.value ? parseDelimited(props.text, props.delimiter, TABLE_ROWS, TABLE_COLUMNS) : null))
</script>

<template>
  <div class="textview">
    <div class="pbar" role="toolbar" :aria-label="`${label} controls`">
      <button v-if="!table" type="button" class="pbtn" :aria-pressed="wrap" @click="wrap = !wrap">Wrap lines</button>
      <button v-if="delimiter" type="button" class="pbtn" :aria-pressed="asText" @click="asText = !asText">Show as text</button>
      <span v-if="table && (table.moreRows || table.moreCols)" class="cap" role="status">
        Showing the first {{ table.rows.length }} rows<template v-if="table.moreCols"> and {{ TABLE_COLUMNS }} columns</template>.
      </span>
      <span v-else-if="truncated" class="cap" role="status">Only the start of the text is shown.</span>
    </div>
    <div v-if="table" class="scroll" tabindex="0" role="region" :aria-label="label">
      <table>
        <tbody>
          <tr v-for="(row, r) in table.rows" :key="r">
            <component :is="r === 0 ? 'th' : 'td'" v-for="(cell, c) in row" :key="c" :scope="r === 0 ? 'col' : undefined">{{ cell }}</component>
          </tr>
        </tbody>
      </table>
    </div>
    <div v-else class="scroll" tabindex="0" role="region" :aria-label="label">
      <pre :class="{ wrap }">{{ text }}</pre>
    </div>
  </div>
</template>

<style scoped src="./previewButtons.css"></style>
<style scoped>
.textview {
  display: flex;
  flex-direction: column;
  min-height: 0;
  height: 100%;
}
.scroll {
  flex: 1 1 auto;
  min-height: 160px;
  overflow: auto;
  background: var(--frk-paper);
}
.scroll:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: -2px;
}
pre {
  margin: 0;
  padding: 12px 14px;
  font: 13px/1.5 var(--frk-mono);
  color: var(--frk-ink);
  white-space: pre;
  tab-size: 4;
}
pre.wrap {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
table {
  border-collapse: collapse;
  font-size: 13px;
}
th,
td {
  padding: 4px 10px;
  border-bottom: 1px solid var(--frk-hairline);
  text-align: left;
  vertical-align: top;
  max-width: 40ch;
  overflow-wrap: anywhere;
}
th {
  position: sticky;
  top: 0;
  background: var(--frk-frame);
  font-weight: 600;
}
.cap {
  font-size: 12px;
  color: var(--frk-ink-muted);
}
</style>
