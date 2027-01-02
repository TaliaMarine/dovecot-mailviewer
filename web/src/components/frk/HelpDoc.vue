<script lang="ts">
// Draws the blocks of a guide (src/help/markdown.ts). Everything is made with Vue's own text nodes, so nothing the guides say can
// become markup: there is no v-html, and a link only ever goes where targetOf allows. A search in a ```query block gets two buttons,
// Copy and Try it; any other code block gets Copy.
import { defineComponent, h, onBeforeUnmount, ref, type PropType, type VNode } from 'vue'
import { plain, targetOf, type Block, type Inline } from '@/help/markdown'

export default defineComponent({
  name: 'HelpDoc',
  props: {
    blocks: { type: Array as PropType<readonly Block[]>, required: true },
    /** The page being drawn: the address of its headings is made from it. */
    page: { type: String, required: true },
    /** Words of the filter, marked where they appear in the text. */
    words: { type: Array as PropType<readonly string[]>, default: () => [] },
  },
  // open(page, anchor): a link to another guide. jump(anchor): a link to a section of this one. try(query): "Try it" on a search.
  emits: { open: null, jump: null, try: null },
  setup(props, { emit }) {
    const copied = ref('')
    const note = ref('')
    let timer = 0
    onBeforeUnmount(() => window.clearTimeout(timer))

    async function copy(key: string, text: string) {
      try {
        await navigator.clipboard.writeText(text)
        copied.value = key
        note.value = 'Copied'
      } catch {
        copied.value = ''
        note.value = 'The browser did not allow copying. Select the text and copy it yourself.'
      }
      window.clearTimeout(timer)
      timer = window.setTimeout(() => {
        copied.value = ''
        note.value = ''
      }, 2500)
    }

    const pattern = () => {
      const words = props.words.filter((w) => w.length > 0)
      return words.length ? new RegExp(`(${words.map((w) => w.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('|')})`, 'gi') : null
    }

    const text = (s: string, re: RegExp | null): (VNode | string)[] => (re ? s.split(re).map((part, i) => (i % 2 ? h('mark', part) : part)) : [s])

    function inline(parts: readonly Inline[], re: RegExp | null): (VNode | string)[] {
      return parts.flatMap((p): (VNode | string)[] => {
        switch (p.t) {
          case 'text':
            return text(p.v, re)
          case 'code':
            return [h('code', text(p.v, re))]
          case 'strong':
            return [h('strong', inline(p.c, re))]
          case 'em':
            return [h('em', inline(p.c, re))]
          case 'link': {
            const to = targetOf(p.href)
            if (!to) return inline(p.c, re)
            if (to.kind === 'external') return [h('a', { href: to.url, target: '_blank', rel: 'noopener noreferrer' }, inline(p.c, re))]
            if (to.kind === 'anchor')
              return [h('a', { href: `#${to.anchor}`, onClick: (e: Event) => (e.preventDefault(), emit('jump', to.anchor)) }, inline(p.c, re))]
            return [
              h('a', { href: `?help=${to.page}`, onClick: (e: Event) => (e.preventDefault(), emit('open', to.page, to.anchor)) }, inline(p.c, re)),
            ]
          }
        }
      })
    }

    const button = (key: string, label: string, hidden: string, onClick: () => void, cls = ''): VNode =>
      h('button', { type: 'button', class: ['act', cls], onClick }, [copied.value === key ? 'Copied' : label, h('span', { class: 'sr-only' }, hidden)])

    let tables = 0
    let codes = 0

    function block(b: Block, re: RegExp | null): VNode {
      switch (b.t) {
        case 'heading': {
          const level = Math.min(6, b.level + 2) // the dialog is h2 and the guide's title h3
          return h(`h${level}`, { id: `help-${b.id}`, tabindex: -1 }, inline(b.c, re))
        }
        case 'para':
          return h('p', inline(b.c, re))
        case 'quote':
          return h('blockquote', b.c.map((x) => block(x, re)))
        case 'rule':
          return h('hr')
        case 'list': {
          const items = b.items.map((item) => h('li', item.map((x) => block(x, re))))
          return b.ordered ? h('ol', { start: b.start }, items) : h('ul', items)
        }
        case 'table': {
          const n = ++tables
          const label = `Table ${n}: ${b.head.map(plain).join(', ')}`.slice(0, 90)
          const align = (i: number) => (b.align[i] ? { style: { textAlign: b.align[i] } } : {})
          return h('div', { class: 'tablewrap', role: 'region', tabindex: 0, 'aria-label': label }, [
            h('table', [
              h('thead', h('tr', b.head.map((c, i) => h('th', { scope: 'col', ...align(i) }, inline(c, re))))),
              h('tbody', b.rows.map((r) => h('tr', r.map((c, i) => h('td', align(i), inline(c, re)))))),
            ]),
          ])
        }
        case 'code': {
          const n = ++codes
          if (b.lang === 'query' || b.lang === 'query-error') {
            const refused = b.lang === 'query-error'
            const rows = b.lines.filter((l) => l.trim() !== '')
            return h(
              'ul',
              { class: ['examples', { refused }], 'aria-label': refused ? 'Example searches that are refused' : 'Example searches' },
              rows.map((q, i) =>
                h('li', { class: 'example' }, [
                  h('code', { class: 'q' }, q),
                  refused ? h('span', { class: 'bad' }, 'Refused') : null,
                  h('span', { class: 'btns' }, [
                    button(`q${n}.${i}`, 'Copy', ` the search ${q}`, () => void copy(`q${n}.${i}`, q)),
                    h(
                      'button',
                      { type: 'button', class: 'act go', onClick: () => emit('try', q) },
                      ['Try it', h('span', { class: 'sr-only' }, ` the search ${q}`)],
                    ),
                  ]),
                ]),
              ),
            )
          }
          const body = b.lines.join('\n')
          return h('div', { class: 'codeblock' }, [
            h('pre', { tabindex: 0 }, h('code', body)),
            button(`c${n}`, 'Copy', ` this ${b.lang || 'text'} block`, () => void copy(`c${n}`, body), 'copy'),
          ])
        }
      }
    }

    return () => {
      tables = 0
      codes = 0
      const re = pattern()
      return h('div', { class: 'doc' }, [
        ...props.blocks.map((b) => block(b, re)),
        h('p', { class: 'sr-only', role: 'status', 'aria-live': 'polite' }, note.value),
      ])
    }
  },
})
</script>

<style scoped>
.doc {
  font-size: 15px;
  line-height: 1.55;
  overflow-wrap: anywhere;
}
.doc :is(h4, h5, h6) {
  margin: 1.6em 0 0.5em;
  line-height: 1.25;
}
.doc h4 {
  font-size: 18px;
  padding-top: 0.4em;
  border-top: 1px solid var(--frk-hairline);
}
.doc h5 {
  font-size: 16px;
}
.doc h6 {
  font-size: 15px;
}
.doc :is(h4, h5, h6):focus {
  outline: none;
}
.doc :is(h4, h5, h6):focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.doc p,
.doc ul,
.doc ol {
  margin: 0.6em 0;
}
.doc ul,
.doc ol {
  padding-left: 1.5em;
}
.doc li > p:first-child {
  margin-top: 0;
}
.doc li > p:last-child {
  margin-bottom: 0;
}
.doc li {
  margin: 0.25em 0;
}
.doc blockquote {
  margin: 0.8em 0;
  padding: 0 0 0 12px;
  border-left: 3px solid var(--frk-hairline);
  color: var(--frk-ink-muted);
}
.doc hr {
  border: 0;
  border-top: 1px solid var(--frk-hairline);
  margin: 1.4em 0;
}
.doc a {
  color: var(--frk-registered);
  text-decoration: underline;
}
.doc a:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.doc code {
  font-family: var(--frk-mono);
  font-size: 0.92em;
  padding: 0 0.25em;
  border-radius: var(--frk-radius-mark);
  background: var(--frk-frame);
}
.doc mark {
  background: color-mix(in srgb, var(--frk-pending) 35%, transparent);
  color: inherit;
  border-radius: var(--frk-radius-mark);
}
.tablewrap {
  margin: 0.8em 0;
  overflow-x: auto;
}
.tablewrap:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
table {
  border-collapse: collapse;
  width: 100%;
  font-size: 14px;
}
th,
td {
  overflow-wrap: break-word;
  text-align: left;
  vertical-align: top;
  padding: 6px 10px;
  border: 1px solid var(--frk-hairline);
}
th {
  background: var(--frk-frame);
  font-weight: 600;
}
.codeblock {
  position: relative;
  margin: 0.8em 0;
}
.codeblock pre {
  margin: 0;
  padding: 12px 14px;
  padding-right: 72px;
  overflow: auto;
  max-height: 60dvh;
  background: var(--frk-frame);
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  font-family: var(--frk-mono);
  font-size: 13px;
  line-height: 1.5;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.codeblock pre:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.codeblock pre code {
  padding: 0;
  background: none;
  font-size: inherit;
}
.codeblock .copy {
  position: absolute;
  top: 8px;
  right: 8px;
}
.doc .examples {
  list-style: none;
  margin: 0.8em 0;
  padding: 0;
  overflow: hidden;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
}
.example {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 0;
  padding: 6px 8px 6px 12px;
  background: var(--frk-frame);
}
.example + .example {
  border-top: 1px solid var(--frk-hairline);
}
.example .q {
  flex: 1;
  min-width: 0;
  padding: 2px 0;
  background: none;
  font-size: 13.5px;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.example .btns {
  flex: none;
  display: flex;
  gap: 6px;
}
.bad {
  flex: none;
  padding: 0 6px;
  border: 1px solid var(--frk-franked);
  border-radius: var(--frk-radius-mark);
  color: var(--frk-ink);
  font-size: 12px;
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
.act:hover {
  background: var(--frk-hover);
}
.act:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.act.go {
  border-color: var(--frk-registered);
  background: var(--frk-registered);
  color: var(--frk-on-accent);
}
.act.go:hover {
  background: var(--frk-registered);
  filter: brightness(1.1);
}
.sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip-path: inset(50%);
  white-space: nowrap;
}
@media (max-width: 560px) {
  .example {
    flex-wrap: wrap;
  }
  .example .q {
    flex-basis: 100%;
  }
}
</style>
