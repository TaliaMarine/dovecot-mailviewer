<script setup lang="ts">
// The form for an access token (docs/spec/10 §3): a new one, or the changes that can be made to one (its name, fewer scopes, other
// restrictions). The organize:write scope is never ticked for the person, whatever the server marks as a default.
import { computed, reactive, ref, useId } from 'vue'
import type { NewToken, Token, TokenChange, TokenOptions, TokenRestrictions } from '@/composables/useTokens'
import { LIFETIMES, ORGANIZE_SCOPE, scopeLabel } from '@/composables/tokenText'

const props = defineProps<{
  options: TokenOptions
  /** The token being edited, or nothing for a new one. */
  token?: Token
  lenses: readonly string[]
  folders: readonly string[]
  cases: readonly string[]
  bundles: readonly string[]
  busy: boolean
  problem: string
}>()
const emit = defineEmits<{ create: [input: NewToken]; save: [change: TokenChange]; cancel: [] }>()

const uid = useId()
const editing = computed(() => !!props.token)
const name = ref(props.token?.name ?? '')
const maxDays = computed(() => Math.max(1, props.options.max_lifetime_days))
const lifetimes = computed(() => LIFETIMES.filter((d) => d <= maxDays.value))
const lifetime = ref<string>(String(lifetimes.value.includes(30) ? 30 : (lifetimes.value[lifetimes.value.length - 1] ?? 'custom')))
const customDays = ref<number>(Math.min(180, maxDays.value))

/** The scopes offered: all of them for a new token, and only what the token has for an existing one (scopes can only shrink). */
const offered = computed(() => (props.token ? props.options.scopes.filter((s) => props.token!.scopes.includes(s.name)) : props.options.scopes))
const scopes = ref<string[]>(props.token ? [...props.token.scopes] : props.options.scopes.filter((s) => s.default && s.name !== ORGANIZE_SCOPE).map((s) => s.name))

const r = props.token?.restrictions
const picks = reactive({
  lenses: [...(r?.lenses ?? [])],
  folders: [...(r?.mailboxes ?? [])],
  cases: [...(r?.cases ?? [])],
  bundles: [...(r?.exclude_bundles ?? [])],
})
const notBefore = ref(r?.not_before ?? '')

/** A choice the token already holds stays on the list even when the thing it names is gone, so that it can be taken off. */
const withHeld = (known: readonly string[], held: readonly string[]) => [...known, ...held.filter((h) => !known.includes(h))]

const restricted = computed(() => picks.lenses.length + picks.folders.length + picks.cases.length + picks.bundles.length + (notBefore.value ? 1 : 0))
const openRestrictions = ref(editing.value && restricted.value > 0)

const days = computed(() => {
  if (lifetime.value === 'none') return 0
  if (lifetime.value === 'custom') return Math.trunc(Number(customDays.value))
  return Number(lifetime.value)
})
const daysValid = computed(() => lifetime.value === 'none' || (Number.isInteger(days.value) && days.value >= 1 && days.value <= maxDays.value))
const nameOk = computed(() => name.value.trim().length >= 1 && name.value.trim().length <= 80)
const canSubmit = computed(() => nameOk.value && scopes.value.length > 0 && (editing.value || daysValid.value) && !props.busy)
const missing = computed(() => {
  if (!nameOk.value) return 'Give the token a name.'
  if (!scopes.value.length) return 'Choose at least one scope.'
  if (!editing.value && !daysValid.value) return `Choose a lifetime of 1 to ${maxDays.value} days.`
  return ''
})

const restrictions = (): TokenRestrictions => ({
  ...(picks.lenses.length ? { lenses: [...picks.lenses] } : {}),
  ...(picks.folders.length ? { mailboxes: [...picks.folders] } : {}),
  ...(picks.cases.length ? { cases: [...picks.cases] } : {}),
  ...(picks.bundles.length ? { exclude_bundles: [...picks.bundles] } : {}),
  ...(notBefore.value ? { not_before: notBefore.value } : {}),
})

function submit() {
  if (!canSubmit.value) return
  const ordered = props.options.scopes.map((s) => s.name).filter((s) => scopes.value.includes(s))
  if (props.token) {
    const shrunk = ordered.length !== props.token.scopes.length
    emit('save', { name: name.value.trim(), ...(shrunk ? { scopes: ordered } : {}), restrictions: restrictions() })
  } else {
    emit('create', { name: name.value.trim(), scopes: ordered, restrictions: restrictions(), expires_in_days: days.value })
  }
}

const groups = computed(() => [
  { id: 'lenses' as const, legend: 'Only these lenses', choices: withHeld(props.lenses, picks.lenses), none: 'You have no lenses.' },
  { id: 'folders' as const, legend: 'Only these folders', choices: withHeld(props.folders, picks.folders), none: 'The folders are not loaded yet.' },
  { id: 'cases' as const, legend: 'Only these cases', choices: withHeld(props.cases, picks.cases), none: 'You have no cases.' },
  { id: 'bundles' as const, legend: 'Never anything in these bundles', choices: withHeld(props.bundles, picks.bundles), none: '' },
])
</script>

<template>
  <form class="form" novalidate @submit.prevent="submit">
    <div class="field">
      <label :for="`${uid}-nameinput`">Name</label>
      <input :id="`${uid}-nameinput`" v-model="name" type="text" maxlength="80" autocomplete="off" required placeholder="Claude Code on my laptop" :aria-describedby="`${uid}-name`" />
      <span :id="`${uid}-name`" class="hint">So you can tell tokens apart in the list and in the activity.</span>
    </div>

    <fieldset v-if="!editing" class="group">
      <legend>Expires</legend>
      <label v-for="d in lifetimes" :key="d" class="choice"><input v-model="lifetime" type="radio" :name="`${uid}-life`" :value="String(d)" /> In {{ d }} days</label>
      <label class="choice custom">
        <input v-model="lifetime" type="radio" :name="`${uid}-life`" value="custom" /> In
        <input v-model.number="customDays" type="number" min="1" :max="maxDays" inputmode="numeric" class="days" aria-label="Number of days" :disabled="lifetime !== 'custom'" /> days
      </label>
      <label v-if="options.allow_no_expiry" class="choice"><input v-model="lifetime" type="radio" :name="`${uid}-life`" value="none" /> Never</label>
      <p class="hint">At most {{ maxDays }} days.<template v-if="lifetime === 'none'"> A token that never expires works until you revoke it.</template></p>
    </fieldset>

    <fieldset class="group">
      <legend>What it may do</legend>
      <p v-if="editing" class="hint">Scopes can only be taken away. To give this token more, make a new one.</p>
      <div v-for="s in offered" :key="s.name" class="scope" :class="{ organize: s.name === ORGANIZE_SCOPE }">
        <label class="choice">
          <input v-model="scopes" type="checkbox" :value="s.name" :aria-describedby="`${uid}-${s.name}`" />
          <span><strong>{{ scopeLabel(s.name) }}</strong> <code>{{ s.name }}</code></span>
        </label>
        <p :id="`${uid}-${s.name}`" class="hint">{{ s.description }}</p>
        <p v-if="s.name === ORGANIZE_SCOPE" class="caution">This lets the client add tags and put messages in cases; it never changes your mail server.</p>
      </div>
    </fieldset>

    <details class="limits" :open="openRestrictions" @toggle="openRestrictions = ($event.target as HTMLDetailsElement).open">
      <summary>Limit what this token can see<span v-if="restricted" class="count"> ({{ restricted }} set)</span></summary>
      <p class="hint">Each limit narrows what the client can find and read, whatever it asks for. Leave a list with nothing ticked to not limit it.</p>
      <p v-if="editing && token?.restriction_query" class="hint">
        Now added to everything this token asks for: <code class="query">{{ token.restriction_query }}</code>
      </p>
      <fieldset v-for="g in groups" :key="g.id" class="group inner">
        <legend>{{ g.legend }}</legend>
        <p v-if="!g.choices.length" class="hint">{{ g.none }}</p>
        <div v-else class="checks">
          <label v-for="c in g.choices" :key="c" class="choice"><input v-model="picks[g.id]" type="checkbox" :value="c" /> {{ c }}</label>
        </div>
      </fieldset>
      <div class="field">
        <label :for="`${uid}-floor`">Nothing older than</label>
        <input :id="`${uid}-floor`" v-model="notBefore" type="date" placeholder="YYYY-MM-DD" :aria-describedby="`${uid}-floor-hint`" />
        <span :id="`${uid}-floor-hint`" class="hint">A date as YYYY-MM-DD. Leave it empty for no limit.</span>
      </div>
    </details>

    <p v-if="problem" class="problem" role="alert">{{ problem }}</p>
    <p v-if="missing" class="hint" role="status">{{ missing }}</p>
    <div class="actions">
      <button type="button" class="btn" @click="emit('cancel')">Cancel</button>
      <button type="submit" class="btn primary" :disabled="!canSubmit">{{ editing ? 'Save the changes' : 'Make the token' }}</button>
    </div>
  </form>
</template>

<style scoped src="./tokenDialog.css" />
<style scoped>
.form {
  margin-top: 8px;
}
.group {
  margin: 0 0 12px;
  padding: 8px 12px 10px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
}
.group legend {
  padding: 0 6px;
  font-size: 14px;
  font-weight: 600;
}
.group.inner {
  margin-top: 8px;
}
.group.inner legend {
  font-weight: 400;
}
.choice {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 28px;
  font-size: 14px;
}
.choice input {
  flex: none;
}
.days {
  width: 5em;
  box-sizing: border-box;
  min-height: 28px;
  padding: 0 6px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-paper);
  color: var(--frk-ink);
  font: inherit;
}
.days:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 1px;
}
.scope {
  margin-bottom: 6px;
}
.scope .hint {
  margin: 0 0 0 26px;
}
.scope.organize {
  margin-top: 10px;
  padding: 8px 10px;
  border: 1px solid var(--frk-pending);
  border-left-width: 4px;
  border-radius: var(--frk-radius-control);
}
.caution {
  margin: 4px 0 0 26px;
  font-size: 13px;
  font-weight: 600;
}
code {
  font-family: var(--frk-mono, monospace);
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.query {
  color: var(--frk-ink);
  overflow-wrap: anywhere;
}
.limits {
  margin: 0 0 12px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  padding: 8px 12px;
}
.limits > summary {
  cursor: pointer;
  font-weight: 600;
  font-size: 14px;
}
.limits > summary:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.count {
  font-weight: 400;
  color: var(--frk-ink-muted);
}
.checks {
  max-height: 150px;
  overflow: auto;
}
.actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
</style>
