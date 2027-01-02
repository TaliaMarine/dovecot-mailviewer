<script setup lang="ts">
// The reader for real mail. The server has already sanitised the HTML. It is cleaned again here and shown in the same
// sandboxed frame as the prototype's (mail/frame.ts), where nothing can run or load.
import { computed, ref } from 'vue'
import { mdiArrowLeft, mdiDownload, mdiPaperclip } from '@mdi/js'
import { cleanForFrame, frameDocument, hostOf, FRAME_SANDBOX } from '@/mail/frame'
import { useMailFrame } from '@/composables/useMailFrame'
import { describe, type Problem } from '@/api/problems'
import type { MessageDetail } from '@/composables/useLiveMail'
import { chooseKind } from '@/preview/kinds'
import LivePreviewDialog from './LivePreviewDialog.vue'

const props = defineProps<{
  message: MessageDetail | null
  loading: boolean
  error: Problem | null
  showBack: boolean
  imageError?: Problem | null
  /** The message is hidden (06 §8), and by what, when the server said. */
  hidden?: boolean
  hiddenBy?: string
  ignoreError?: Problem | null
  /** Read in this app. */
  read?: boolean
  /** The conversation this message is in, when known: the reader offers to show all of it. */
  threadId?: number
  /** The message can be tagged: a search showed it, so it has an id in the index. */
  canTag?: boolean
  /** Its tags. */
  tags?: readonly string[]
}>()
const emit = defineEmits<{ back: []; loadImages: []; trustSender: [address: string]; forgetSender: [address: string]; ignore: []; restore: []; toggleRead: []; showThread: []; tag: [] }>()

const { setFrame, hoverUrl, frameHeight, onLoad } = useMailFrame({ navigate: true })
// The frame may only reach the image proxy, and only when the server proxied images in this very message.
const srcdoc = computed(() =>
  props.message?.html
    ? frameDocument(cleanForFrame(props.message.html), { imageProxyOrigin: props.message.remote_images_proxied > 0 ? window.location.origin : undefined })
    : '',
)

const full = new Intl.DateTimeFormat('en-GB', { dateStyle: 'full', timeStyle: 'short' })
const who = (a: { name?: string; address: string }) => (a.name ? `${a.name} <${a.address}>` : a.address)
const names = (list: { name?: string; address: string }[]) => list.map(who).join(', ')
const size = (n: number) => (n < 1024 ? `${n} B` : n < 1024 * 1024 ? `${Math.round(n / 1024)} KB` : `${(n / 1024 / 1024).toFixed(1)} MB`)
const href = (i: number) => `/api/v1/messages/${encodeURIComponent(props.message!.id)}/attachments/${i}`
const sourceHref = computed(() => `/api/v1/messages/${encodeURIComponent(props.message?.id ?? '')}/raw`)
const previewDialog = ref<InstanceType<typeof LivePreviewDialog>>()
/** Files that are shown inline or as a card with their text: not the ones that are download-only (programs, SVG, web pages, mislabelled). */
const canPreview = (a: { filename: string; content_type: string; size: number }) => !['risky', 'svg', 'html', 'mismatch'].includes(chooseKind({ mime: a.content_type, filename: a.filename, size: a.size }).reason ?? '')
const preview = (a: { index: number; filename: string; content_type: string; size: number }) =>
  props.message && previewDialog.value?.show({ messageId: props.message.id, index: a.index, filename: a.filename, mime: a.content_type, size: a.size })
const shown = computed(() => (props.message?.attachments ?? []).filter((a) => !a.inline || a.filename))
</script>

<template>
  <article class="reader" :aria-label="message ? `Message: ${message.subject || '(no subject)'}` : 'Message'" :aria-busy="loading">
    <button v-if="showBack" type="button" class="back" aria-label="Back to list (Esc)" @click="emit('back')">
      <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiArrowLeft" /></svg>
    </button>

    <p v-if="error" class="problem" role="alert">{{ describe(error) }}</p>
    <div v-else-if="loading" class="skeleton" aria-hidden="true"><span /><span /><span /></div>

    <template v-else-if="message">
      <header class="head">
        <h1 dir="auto">{{ message.subject || '(no subject)' }}</h1>
        <p class="meta">
          <span class="who" dir="auto">{{ names(message.from) || 'Unknown sender' }}</span>
        </p>
        <p v-if="message.to.length" class="meta dim"><span class="k">To</span> {{ names(message.to) }}</p>
        <p v-if="message.cc.length" class="meta dim"><span class="k">Cc</span> {{ names(message.cc) }}</p>
        <p class="meta dim tnum">
          <time :datetime="message.date">{{ full.format(new Date(message.date)) }}</time>
          · {{ message.mailbox }} · {{ size(message.size) }}
          · <a class="link" :href="sourceHref" download="message.eml">Download source</a>
        </p>
        <slot name="bundle" />
      </header>

      <div v-if="hidden" class="notice calm" role="status">
        <p>
          Hidden from search, counts and the folders{{ hiddenBy ? `, ${hiddenBy}` : '' }}. It is kept, and shows again when you choose.
        </p>
        <p class="actions">
          <button type="button" class="act" @click="emit('restore')">Show it again</button>
        </p>
      </div>
      <p v-else class="actions">
        <button type="button" class="act" @click="emit('toggleRead')">{{ read ? 'Mark as unread' : 'Mark as read' }}</button>
        <button v-if="threadId" type="button" class="act" @click="emit('showThread')">Show the conversation</button>
        <button v-if="canTag" type="button" class="act" title="Tag this message (l)" @click="emit('tag')">Tag…</button>
        <span v-if="tags?.length" class="msgtags" aria-label="Tags"><span v-for="t in tags" :key="t" class="mt">{{ t }}</span></span>
        <button type="button" class="act" @click="emit('ignore')">Ignore this message</button>
      </p>
      <slot name="note" />
      <p v-if="ignoreError" class="problem inline" role="alert">{{ describe(ignoreError) }}</p>

      <div v-if="message.remote_images_blocked > 0" class="notice" role="status">
        <p>
          {{ message.remote_images_blocked }} remote {{ message.remote_images_blocked === 1 ? 'image is' : 'images are' }} blocked. Loading them tells the sender
          this message was opened. Franking fetches images for you, so the sender does not learn who you are or where you are.
        </p>
        <p class="actions">
          <button type="button" class="act" @click="emit('loadImages')">Load images</button>
          <button v-if="message.sender" type="button" class="act" @click="emit('trustSender', message.sender)">Always load images from {{ message.sender }}</button>
        </p>
      </div>
      <div v-else-if="message.remote_images_proxied > 0" class="notice calm" role="status">
        <p>
          Remote images are shown, fetched through Franking. The sender can tell the message was opened, but not by whom or from where.
          <template v-if="message.sender_images_allowed">You always load images from {{ message.sender }}.</template>
        </p>
        <p v-if="message.sender_images_allowed && message.sender" class="actions">
          <button type="button" class="act" @click="emit('forgetSender', message.sender)">Stop loading images from {{ message.sender }}</button>
        </p>
      </div>
      <p v-if="imageError" class="problem inline" role="alert">{{ describe(imageError) }}</p>

      <ul v-if="shown.length" class="atts" aria-label="Attachments">
        <li v-for="a in shown" :key="a.index">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiPaperclip" /></svg>
          <a :href="href(a.index)" download class="name">{{ a.filename }}</a>
          <span class="size tnum">{{ size(a.size) }}</span>
          <button v-if="canPreview(a)" type="button" class="act previewbtn" :aria-label="`Preview ${a.filename}`" @click="preview(a)">Preview</button>
          <svg class="dl" viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiDownload" /></svg>
        </li>
      </ul>

      <div class="body">
        <iframe v-if="srcdoc" :ref="setFrame" title="Message body" :sandbox="FRAME_SANDBOX" referrerpolicy="no-referrer" :srcdoc="srcdoc" :style="{ height: `${frameHeight}px` }" @load="onLoad" />
        <!-- Plain text is shown as text, with line breaks kept, never interpreted as HTML. -->
        <div v-else-if="message.text" class="plain" dir="auto">{{ message.text }}</div>
        <p v-else class="dim">This message has no text.</p>
      </div>

      <div v-if="hoverUrl" class="linkchip" role="status">
        <strong>{{ hostOf(hoverUrl).host }}</strong><span class="rest">{{ hostOf(hoverUrl).rest }}</span>
      </div>
    </template>

    <div v-else class="empty">
      <p class="lead">Select a message to read it.</p>
      <p class="dim">j and k move through the list.</p>
    </div>
    <LivePreviewDialog ref="previewDialog" />
  </article>
</template>

<style scoped>
.reader {
  position: relative;
  height: 100%;
  overflow: auto;
  background: var(--frk-paper);
}
.back {
  all: unset;
  position: absolute;
  top: 10px;
  left: 8px;
  display: grid;
  place-items: center;
  width: 32px;
  height: 32px;
  border-radius: var(--frk-radius-control);
  cursor: pointer;
}
.back:hover {
  background: var(--frk-hover);
}
.back:focus-visible,
.link:focus-visible,
.name:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
svg {
  width: 20px;
  height: 20px;
  fill: currentColor;
}
.head {
  padding: 14px 20px 10px;
  border-bottom: 1px solid var(--frk-hairline);
}
.back + .head,
.back ~ .head {
  padding-left: 48px;
}
h1 {
  margin: 0 0 6px;
  font-size: 19px;
  line-height: 1.3;
  font-weight: 600;
  overflow-wrap: anywhere;
}
.meta {
  margin: 3px 0 0;
  font-size: 13px;
  overflow-wrap: anywhere;
}
.dim {
  color: var(--frk-ink-muted);
}
.who {
  font-weight: 600;
}
.k {
  display: inline-block;
  min-width: 2em;
  font-weight: 600;
}
.link {
  all: unset;
  cursor: pointer;
  color: var(--frk-registered);
  text-decoration: underline;
}
.notice p {
  margin: 0;
}
.notice .actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 8px;
}
.msgtags {
  display: inline-flex;
  gap: 4px;
  margin-left: 4px;
}
.mt {
  padding: 0 8px;
  border: 1px solid var(--frk-hairline);
  border-radius: 10px;
  font-size: 12px;
  line-height: 20px;
  color: var(--frk-ink-muted);
}
.act {
  all: unset;
  cursor: pointer;
  padding: 3px 10px;
  color: var(--frk-ink);
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-paper);
  overflow-wrap: anywhere;
}
.act:hover {
  background: var(--frk-hover);
}
.act:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.notice.calm {
  color: var(--frk-ink-muted);
  outline-color: var(--frk-hairline);
}
.problem.inline {
  margin: 8px 20px 0;
}
.notice {
  margin: 12px 20px 0;
  padding: 8px 12px;
  font-size: 13px;
  color: var(--frk-pending);
  outline: 1px dashed var(--frk-pending);
  outline-offset: -1px;
  border-radius: var(--frk-radius-control);
}
.problem {
  margin: 24px 20px;
  padding: 10px 12px;
  color: var(--frk-franked);
  border: 1px solid var(--frk-franked);
  border-radius: var(--frk-radius-control);
}
.atts {
  list-style: none;
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin: 12px 20px 0;
  padding: 0;
}
.atts li {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 4px 10px;
  background: var(--frk-frame);
  border-radius: var(--frk-radius-control);
  font-size: 13px;
}
.atts svg {
  width: 16px;
  height: 16px;
  color: var(--frk-ink-muted);
}
.name {
  color: var(--frk-ink);
}
.previewbtn {
  padding: 1px 8px;
  font-size: 12px;
}
.size {
  color: var(--frk-ink-muted);
}
.body {
  padding: 16px 20px 0;
}
iframe {
  display: block;
  width: 100%;
  max-width: 72ch;
  border: 0;
  background: var(--frk-paper);
}
.plain {
  max-width: 72ch;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  line-height: 1.55;
  font-size: 15px;
  text-wrap: pretty;
}
.linkchip {
  position: sticky;
  bottom: 0;
  margin-top: 8px;
  display: inline-block;
  max-width: 100%;
  box-sizing: border-box;
  padding: 4px 10px;
  font-size: 12px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  background: var(--frk-frame);
  border-top: 1px solid var(--frk-hairline);
  border-right: 1px solid var(--frk-hairline);
  border-radius: 0 var(--frk-radius-control) 0 0;
}
.rest {
  color: var(--frk-ink-muted);
}
.skeleton {
  padding: 20px;
  display: grid;
  gap: 12px;
}
.skeleton span {
  height: 14px;
  border-radius: var(--frk-radius-mark);
  background: var(--frk-frame);
}
.skeleton span:nth-child(1) {
  width: 60%;
  height: 22px;
}
.skeleton span:nth-child(3) {
  width: 80%;
}
.empty {
  height: 100%;
  display: grid;
  place-content: center;
  text-align: center;
  gap: 4px;
  padding: 24px;
}
.empty p {
  margin: 0;
}
.lead {
  font-size: 16px;
  font-weight: 600;
}
</style>
