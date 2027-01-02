<script setup lang="ts">
// Settings → Connections (docs/spec/10 §3): the access tokens that let an MCP client (an AI assistant, say) use the person's archive.
// A token has scopes, it can be limited to part of the mail, and it can be revoked at once. Its secret is shown once, when it is made
// or rotated, and is never kept here.
import { computed, nextTick, ref, useId, watch } from 'vue'
import { describe } from '@/api/problems'
import { useTokens, type NewToken, type Token, type TokenChange } from '@/composables/useTokens'
import { BUNDLE_NAMES, endpointUrl, expiryText, isLive, relative, restrictionWords, scopeLabel } from '@/composables/tokenText'
import LiveTokenActivity from './LiveTokenActivity.vue'
import LiveTokenForm from './LiveTokenForm.vue'
import LiveTokenSecret from './LiveTokenSecret.vue'

const props = defineProps<{
  lenses: readonly { name: string }[]
  folders: readonly { name: string; selectable: boolean }[]
  cases: readonly { name: string }[]
  /** The bundles the app has read. Without them the fixed list of bundles is offered. */
  bundles?: readonly { name: string }[]
}>()

const emit = defineEmits<{ help: [page: string] }>()

const tokens = useTokens()
const dialog = ref<HTMLDialogElement>()
const secret = ref<InstanceType<typeof LiveTokenSecret>>()
const heading = ref<HTMLElement>()
const titleId = useId()
const panel = ref<'list' | 'create' | 'edit' | 'activity'>('list')
const current = ref<Token | null>(null)
const confirmRevoke = ref<number | null>(null)
const confirmAll = ref(false)
const message = ref('')
const now = ref(Date.now())

// What "in 23 days" counts from: the moment the list was read.
watch(tokens.tokens, () => (now.value = Date.now()))

const problem = computed(() => (tokens.error.value ? tokens.error.value.detail || describe(tokens.error.value) : ''))
const live = computed(() => tokens.tokens.value.filter((t) => isLive(t, now.value)))
const bundleNames = computed(() => (props.bundles?.length ? props.bundles.map((b) => b.name) : [...BUNDLE_NAMES]))
const folderNames = computed(() => props.folders.filter((f) => f.selectable).map((f) => f.name))
const day = (iso: string) => new Date(iso).toLocaleDateString('en', { year: 'numeric', month: 'short', day: 'numeric' })
const stamp = (iso: string) => new Date(iso).toLocaleString('en', { dateStyle: 'medium', timeStyle: 'short' })
const cls = (t: Token) => (t.revoked_at ? 'revoked' : !isLive(t, now.value) ? 'expired' : '')

async function focusHeading() {
  await nextTick()
  heading.value?.focus()
}

async function go(to: 'list' | 'create' | 'edit' | 'activity', token: Token | null = null) {
  panel.value = to
  current.value = token
  confirmRevoke.value = null
  confirmAll.value = false
  tokens.clearError()
  await focusHeading()
}

async function show() {
  now.value = Date.now()
  message.value = ''
  panel.value = 'list'
  current.value = null
  confirmRevoke.value = null
  confirmAll.value = false
  tokens.clearError()
  dialog.value?.showModal()
  await tokens.load()
}

/** The secret goes straight from the answer to its window; this component keeps nothing of it. */
function showSecret(made: { name: string; secret: string }, rotated: boolean) {
  secret.value?.show({ name: made.name, secret: made.secret, url: endpointUrl(tokens.options.value?.url), rotated })
}

async function create(input: NewToken) {
  const made = await tokens.create(input)
  if (!made) return
  message.value = `Made the token “${made.name}”.`
  panel.value = 'list'
  current.value = null
  showSecret(made, false)
}

async function save(change: TokenChange) {
  if (!current.value) return
  const made = await tokens.update(current.value.id, change)
  if (!made) return
  message.value = `Saved “${made.name}”.`
  await go('list')
}

async function rotate(t: Token) {
  const made = await tokens.rotate(t.id)
  if (!made) return
  message.value = `Rotated “${made.name}”. The old secret no longer works.`
  showSecret(made, true)
}

async function revoke(t: Token) {
  confirmRevoke.value = null
  if (await tokens.revoke(t.id)) message.value = `Revoked “${t.name}”. It stops working at its next call.`
}

async function revokeAll() {
  confirmAll.value = false
  const n = await tokens.revokeAll()
  if (n !== null) message.value = n === 0 ? 'There was no token to revoke.' : `Revoked ${n} ${n === 1 ? 'token' : 'tokens'}. They stop working at their next call.`
}

async function activity(t: Token) {
  await go('activity', t)
  await tokens.loadActivity(t.id)
}

function onSecretClosed() {
  void focusHeading()
}

function close() {
  dialog.value?.close()
}

function onClose() {
  tokens.clearError()
  current.value = null
}

defineExpose({ show })
</script>

<template>
  <dialog ref="dialog" class="dlg" :aria-labelledby="titleId" aria-modal="true" @close="onClose">
    <header>
      <h2 :id="titleId">Connections</h2>
      <span class="spacer" />
      <button type="button" class="btn" @click="close">Close</button>
    </header>
    <p class="sr-only" role="status" aria-live="polite">{{ message }}</p>
    <p v-if="message" class="message" aria-hidden="true">{{ message }}</p>
    <p v-if="problem && (panel === 'list' || panel === 'activity')" class="problem" role="alert">{{ problem }}</p>

    <template v-if="panel === 'list'">
      <div class="bar">
        <h3 ref="heading" tabindex="-1">Access tokens</h3>
        <button type="button" class="link" @click="emit('help', 'ai-agents')">How do I use a token with an AI?</button>
        <span class="spacer" />
        <button type="button" class="btn primary" :disabled="!tokens.options.value?.enabled" @click="go('create')">Make a token…</button>
        <template v-if="live.length">
          <button v-if="!confirmAll" type="button" class="btn" @click="confirmAll = true">Revoke all…</button>
        </template>
      </div>
      <div v-if="confirmAll" class="confirm" role="group" aria-label="Revoke all tokens">
        <span class="warn">Revoke all {{ live.length }} {{ live.length === 1 ? 'token' : 'tokens' }}? Each stops working at its next call.</span>
        <button type="button" class="btn small danger" :disabled="tokens.busy.value" @click="revokeAll">Revoke all</button>
        <button type="button" class="btn small" @click="confirmAll = false">Keep them</button>
      </div>
      <p v-if="tokens.options.value && !tokens.options.value.enabled" class="hint">The administrator has turned access tokens off.</p>

      <ul v-if="tokens.tokens.value.length" class="list" aria-label="Your access tokens">
        <li v-for="t in tokens.tokens.value" :key="t.id" :class="cls(t)">
          <div class="top">
            <strong class="name">{{ t.name }}</strong>
            <code class="prefix">{{ t.prefix }}…</code>
            <span class="state" :data-state="cls(t) || 'live'">{{ expiryText(t, now) }}</span>
          </div>
          <ul class="chips" aria-label="Scopes">
            <li v-for="s in t.scopes" :key="s" :title="s" :class="{ organize: s === 'organize:write' }">{{ scopeLabel(s) }}</li>
          </ul>
          <ul v-if="restrictionWords(t.restrictions).length" class="words" aria-label="Limits">
            <li v-for="w in restrictionWords(t.restrictions)" :key="w">{{ w }}</li>
          </ul>
          <p v-else class="meta">Not limited: it can see all of your mail that its scopes allow.</p>
          <p class="meta">
            Created {{ day(t.created_at) }}<template v-if="t.rotated_at">, rotated {{ day(t.rotated_at) }}</template>.
            <template v-if="t.last_used_at">Last used <time :datetime="t.last_used_at" :title="stamp(t.last_used_at)">{{ relative(t.last_used_at, now) }}</time><template v-if="t.last_used_ip"> from {{ t.last_used_ip }}</template><template v-if="t.last_client"> by {{ t.last_client }}</template>.</template>
            <template v-else>Never used.</template>
          </p>
          <div class="row">
            <button type="button" class="btn small" :aria-label="`Activity of ${t.name}`" @click="activity(t)">Activity</button>
            <template v-if="!t.revoked_at">
              <button type="button" class="btn small" :aria-label="`Rotate ${t.name}`" :disabled="tokens.busy.value" @click="rotate(t)">Rotate</button>
              <button type="button" class="btn small" :aria-label="`Edit ${t.name}`" @click="go('edit', t)">Edit</button>
              <button v-if="confirmRevoke !== t.id" type="button" class="btn small" :aria-label="`Revoke ${t.name}`" @click="confirmRevoke = t.id">Revoke…</button>
              <template v-else>
                <span class="warn">It takes effect at the next call the token makes.</span>
                <button type="button" class="btn small danger" :disabled="tokens.busy.value" @click="revoke(t)">Revoke “{{ t.name }}”</button>
                <button type="button" class="btn small" @click="confirmRevoke = null">Keep it</button>
              </template>
            </template>
          </div>
        </li>
      </ul>
      <div v-else-if="tokens.options.value" class="empty">
        <p><strong>No tokens yet.</strong></p>
        <p>An access token lets an AI assistant or another program that speaks MCP search and read your archive, and nothing more than you allow.</p>
        <p>Make one, choose what it may do and which mail it can see, then copy its secret into the program. You can revoke it at any time.</p>
      </div>
      <p v-else-if="tokens.busy.value" role="status">Loading…</p>
    </template>

    <template v-else-if="panel === 'create' && tokens.options.value">
      <h3 ref="heading" tabindex="-1">Make a token</h3>
      <LiveTokenForm :options="tokens.options.value" :lenses="lenses.map((l) => l.name)" :folders="folderNames" :cases="cases.map((c) => c.name)" :bundles="bundleNames" :busy="tokens.busy.value" :problem="problem" @create="create" @cancel="go('list')" />
    </template>

    <template v-else-if="panel === 'edit' && tokens.options.value && current">
      <h3 ref="heading" tabindex="-1">Edit “{{ current.name }}”</h3>
      <LiveTokenForm :options="tokens.options.value" :token="current" :lenses="lenses.map((l) => l.name)" :folders="folderNames" :cases="cases.map((c) => c.name)" :bundles="bundleNames" :busy="tokens.busy.value" :problem="problem" @save="save" @cancel="go('list')" />
    </template>

    <template v-else-if="panel === 'activity' && current">
      <div class="bar">
        <h3 ref="heading" tabindex="-1">Activity of “{{ current.name }}”</h3>
        <span class="spacer" />
        <button type="button" class="btn small" :disabled="tokens.activityLoading.value" @click="tokens.loadActivity(current.id)">Refresh</button>
        <button type="button" class="btn small" @click="go('list')">Back to the tokens</button>
      </div>
      <p class="hint">The last calls this token made, newest first, up to 500. Only the arguments are kept, shortened; never the content of a message.</p>
      <LiveTokenActivity :calls="tokens.activity.value" :loading="tokens.activityLoading.value" />
    </template>

    <LiveTokenSecret ref="secret" @closed="onSecretClosed" />
  </dialog>
</template>

<style scoped src="./tokenDialog.css" />
<style scoped>
.dlg {
  width: min(760px, calc(100vw - 32px));
  max-height: calc(100dvh - 48px);
  padding: 18px 22px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-float);
  background: var(--frk-paper);
  color: var(--frk-ink);
  box-shadow: 0 12px 40px color-mix(in srgb, var(--frk-ink) 22%, transparent);
}
.dlg::backdrop {
  background: color-mix(in srgb, var(--frk-ink) 35%, transparent);
}
header {
  display: flex;
  align-items: center;
}
h2 {
  margin: 0;
  font-size: 18px;
}
h3 {
  margin: 0;
  font-size: 15px;
}
h3:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.spacer {
  flex: 1;
}
.bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin: 12px 0 8px;
}
.link {
  padding: 0;
  border: 0;
  background: none;
  color: var(--frk-registered);
  font: inherit;
  font-size: 13px;
  text-decoration: underline;
  cursor: pointer;
}
.link:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.message {
  margin: 8px 0 0;
  font-size: 13px;
  color: var(--frk-registered);
}
.confirm {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
}
.warn {
  font-size: 13px;
  color: var(--frk-franked);
}
.list {
  list-style: none;
  margin: 8px 0 0;
  padding: 0;
  max-height: 56dvh;
  overflow: auto;
}
.list > li {
  padding: 10px 0;
  border-top: 1px solid var(--frk-hairline);
}
.list > li.revoked,
.list > li.expired {
  color: var(--frk-ink-muted);
}
.list > li.revoked .name {
  text-decoration: line-through;
}
.top {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 4px 10px;
}
.name {
  overflow-wrap: anywhere;
}
.prefix {
  font-family: var(--frk-mono, monospace);
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.state {
  margin-left: auto;
  padding: 0 8px;
  border: 1px solid var(--frk-hairline);
  border-radius: 10px;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.state[data-state='live'] {
  color: var(--frk-registered);
  border-color: var(--frk-registered);
}
.state[data-state='expired'],
.state[data-state='revoked'] {
  color: var(--frk-ink-muted);
}
.chips,
.words {
  list-style: none;
  margin: 6px 0 0;
  padding: 0;
}
.chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.chips li {
  padding: 0 8px;
  border: 1px solid var(--frk-hairline);
  border-radius: 10px;
  background: var(--frk-select);
  font-size: 12px;
}
.chips li.organize {
  border-color: var(--frk-pending);
}
.words {
  font-size: 13px;
}
.words li::before {
  content: '• ';
}
.meta {
  margin: 6px 0 0;
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-top: 8px;
}
.empty {
  margin-top: 8px;
  padding: 4px 0;
  color: var(--frk-ink-muted);
}
.empty p {
  margin: 6px 0;
}
@media (max-width: 560px) {
  .dlg {
    padding: 14px 14px;
  }
  .state {
    margin-left: 0;
  }
}
</style>
