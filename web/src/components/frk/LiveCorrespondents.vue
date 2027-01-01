<script setup lang="ts">
// The People view (docs/spec/06 §5): the people you wrote to or heard from, merged by address, and one person's card. Everything is
// derived by the server from the mail that is shown, so ignored mail never counts. Choosing "their mail" searches for it.
import { computed, onMounted, watch } from 'vue'
import { mdiStar, mdiStarOutline } from '@mdi/js'
import { describe } from '@/api/problems'
import { fromQuery, monthBars, orgQuery, replyTime, toQuery, useCorrespondents, type Correspondent, type Organisation } from '@/composables/useCorrespondents'

const emit = defineEmits<{ search: [query: string] }>()
const c = useCorrespondents()
// Top-level refs, so the template unwraps them.
const tab = c.tab
const searchText = c.search
const sortBy = c.sort
const vipOnly = c.vipOnly
const org = c.org
const card = c.card

const fmt = (n: number) => n.toLocaleString('en')
const day = (iso: string) => new Date(iso).toLocaleDateString('en', { year: 'numeric', month: 'short', day: 'numeric' })
const BAR_MAX = 36

let timer = 0
function typed() {
  window.clearTimeout(timer)
  timer = window.setTimeout(() => void c.load(), 250)
}
watch([sortBy, vipOnly, org, tab], () => {
  window.clearTimeout(timer)
  void c.load()
})
onMounted(() => void c.load())

const bars = computed(() => (card.value ? monthBars(card.value.monthly, BAR_MAX) : []))
const sparkLabel = computed(() => {
  const m = card.value?.monthly ?? []
  if (!m.length) return 'No mail by month.'
  return `Mail by month, ${m[0]!.month} to ${m[m.length - 1]!.month}: ${fmt(m.reduce((n, x) => n + x.received, 0))} received, ${fmt(m.reduce((n, x) => n + x.sent, 0))} sent.`
})
const displayName = (p: Pick<Correspondent, 'name' | 'address'>) => p.name || p.address

function chooseOrg(o: Organisation) {
  org.value = o.domain
  tab.value = 'people'
}
function toggleVip() {
  if (card.value) void c.setVip(card.value.address, !card.value.vip)
}
defineExpose({ reload: c.load })
</script>

<template>
  <section class="people" aria-label="People">
    <div class="listcol" :class="{ hidden: !!card || c.cardLoading.value || !!c.cardError.value }">
      <div class="head">
        <h1>People</h1>
        <div class="seg words" role="group" aria-label="Group by">
          <button type="button" :aria-pressed="tab === 'people'" @click="tab = 'people'">People</button>
          <button type="button" :aria-pressed="tab === 'organisations'" @click="(org = ''), (tab = 'organisations')">Organisations</button>
        </div>
      </div>
      <div class="controls">
        <label class="field">
          <span class="sr-only">Search by name or address</span>
          <input v-model="searchText" type="search" placeholder="Name or address" autocomplete="off" spellcheck="false" @input="typed" />
        </label>
        <label class="field">
          <span class="sr-only">Order</span>
          <select v-model="sortBy">
            <option value="volume">Most mail</option>
            <option value="recent">Latest contact</option>
            <option value="name">Name</option>
          </select>
        </label>
        <label class="check"><input v-model="vipOnly" type="checkbox" /> VIPs only</label>
      </div>
      <p v-if="org" class="chip">
        At {{ org }}
        <button type="button" class="link" @click="org = ''">Show everyone</button>
        <button type="button" class="link" @click="emit('search', orgQuery(org))">Search their mail</button>
      </p>
      <p class="count tnum" aria-live="polite">
        <template v-if="c.loading.value && !(tab === 'people' ? c.people.value.length : c.orgs.value.length)">Loading…</template>
        <template v-else>{{ fmt(c.total.value) }} {{ tab === 'people' ? (c.total.value === 1 ? 'person' : 'people') : c.total.value === 1 ? 'organisation' : 'organisations' }}</template>
      </p>
      <p v-if="c.error.value" class="problem" role="alert">{{ describe(c.error.value) }} <button type="button" class="link" @click="c.load()">Try again</button></p>

      <ul v-if="tab === 'people'" class="rows" aria-label="People">
        <li v-for="p in c.people.value" :key="p.address">
          <button type="button" class="row" :aria-current="card?.address === p.address ? 'true' : undefined" @click="c.open(p.address)">
            <span class="who">
              <span class="name">{{ displayName(p) }}<span v-if="p.vip" class="vip"> VIP</span></span>
              <span v-if="p.name" class="addr">{{ p.address }}</span>
            </span>
            <span class="vol tnum">{{ fmt(p.received) }} received, {{ fmt(p.sent) }} sent</span>
            <span class="last tnum">{{ day(p.last_at) }}</span>
          </button>
        </li>
      </ul>
      <ul v-else class="rows" aria-label="Organisations">
        <li v-for="o in c.orgs.value" :key="o.domain">
          <button type="button" class="row" @click="chooseOrg(o)">
            <span class="who">
              <span class="name">{{ o.domain }}<span v-if="o.vips" class="vip"> {{ o.vips }} VIP</span></span>
              <span class="addr">{{ fmt(o.people) }} {{ o.people === 1 ? 'person' : 'people' }}</span>
            </span>
            <span class="vol tnum">{{ fmt(o.received) }} received, {{ fmt(o.sent) }} sent</span>
            <span class="last tnum">{{ day(o.last_at) }}</span>
          </button>
        </li>
      </ul>
      <p v-if="!c.loading.value && !c.error.value && !(tab === 'people' ? c.people.value.length : c.orgs.value.length)" class="empty">
        Nobody matches. Clear the search, or the VIP filter.
      </p>
      <button v-if="c.next.value" type="button" class="more" :disabled="c.loading.value" @click="c.more()">Show more</button>
    </div>

    <article v-if="card" class="card" aria-label="Person">
      <button type="button" class="back" @click="c.closeCard()">Back to the list</button>
      <header>
        <h2>{{ card.names[0]?.name || card.address }}</h2>
        <p class="addr">{{ card.address }}</p>
        <button type="button" class="vipbtn" :aria-pressed="card.vip" @click="toggleVip">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="card.vip ? mdiStar : mdiStarOutline" /></svg>
          {{ card.vip ? 'VIP' : 'Mark as VIP' }}
        </button>
      </header>
      <div class="actions">
        <button type="button" class="act" @click="emit('search', fromQuery(card.address))">Mail from them</button>
        <button type="button" class="act" @click="emit('search', toQuery(card.address))">Mail to them</button>
        <button type="button" class="act" @click="emit('search', `participant:${card.address}`)">Everything with them</button>
        <button type="button" class="act" @click="emit('search', orgQuery(card.domain))">Everyone at {{ card.domain }}</button>
      </div>
      <dl class="facts">
        <div><dt>Received</dt><dd class="tnum">{{ fmt(card.received) }}</dd></div>
        <div><dt>Sent</dt><dd class="tnum">{{ fmt(card.sent) }}</dd></div>
        <div><dt>First contact</dt><dd>{{ day(card.first_at) }}</dd></div>
        <div><dt>Last contact</dt><dd>{{ day(card.last_at) }}</dd></div>
        <div><dt>Conversations</dt><dd class="tnum">{{ fmt(card.threads) }}</dd></div>
        <div><dt>Files exchanged</dt><dd class="tnum">{{ fmt(card.shared_files) }}<span v-if="card.shared_attachments > card.shared_files" class="muted"> ({{ fmt(card.shared_attachments) }} attachments)</span></dd></div>
        <div><dt>You reply in</dt><dd>{{ replyTime(card.my_reply_secs) }}</dd></div>
        <div><dt>They reply in</dt><dd>{{ replyTime(card.their_reply_secs) }}</dd></div>
      </dl>
      <p class="note">Reply times are medians over conversations you share. Replies after 90 days are not counted.</p>

      <section v-if="card.monthly.length" aria-label="Mail by month">
        <h3>By month</h3>
        <svg class="spark" role="img" :aria-label="sparkLabel" :viewBox="`0 0 ${card.monthly.length * 8} ${BAR_MAX * 2 + 2}`" preserveAspectRatio="none">
          <g v-for="(b, i) in bars" :key="card.monthly[i]!.month">
            <rect class="recv" :x="i * 8 + 1" :y="BAR_MAX - b.received" width="6" :height="b.received" />
            <rect class="sent" :x="i * 8 + 1" :y="BAR_MAX + 2" width="6" :height="b.sent" />
          </g>
        </svg>
        <p class="legend"><span class="key recv" aria-hidden="true" /> Received (above) <span class="key sent" aria-hidden="true" /> Sent (below), {{ card.monthly[0]!.month }} to {{ card.monthly[card.monthly.length - 1]!.month }}</p>
      </section>

      <section v-if="card.names.length > 1" aria-label="Names">
        <h3>Names seen</h3>
        <ul class="plain"><li v-for="n in card.names" :key="n.name">{{ n.name }} <span class="muted tnum">{{ fmt(n.count) }}</span></li></ul>
      </section>
      <section v-if="card.aliases.length" aria-label="Other addresses">
        <h3>Possibly the same person</h3>
        <p class="note">These addresses wrote under the same name. They are not merged.</p>
        <ul class="plain"><li v-for="a in card.aliases" :key="a"><button type="button" class="link" @click="c.open(a)">{{ a }}</button></li></ul>
      </section>
    </article>
    <p v-else-if="c.cardLoading.value" class="card pad" role="status">Loading…</p>
    <div v-else-if="c.cardError.value" class="card pad" role="alert">
      <p>{{ c.cardError.value.status === 404 ? 'Nobody by that address is in the mail that is shown.' : describe(c.cardError.value) }}</p>
      <button type="button" class="link" @click="c.closeCard()">Back to the list</button>
    </div>
    <div v-else class="card pad idle"><p class="lead">Choose a person to see their card.</p></div>
  </section>
</template>

<style scoped>
.people {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  background: var(--frk-paper);
  color: var(--frk-ink);
}
.listcol {
  flex: none;
  width: min(460px, 100%);
  display: flex;
  flex-direction: column;
  min-height: 0;
  overflow-y: auto;
  border-right: 1px solid var(--frk-hairline);
}
.card {
  flex: 1;
  min-width: 0;
  overflow-y: auto;
  padding: 16px 20px 32px;
}
.pad {
  padding: 16px 20px;
}
.idle {
  color: var(--frk-ink-muted);
}
.head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 12px 12px 4px;
}
h1 {
  margin: 0;
  font-size: 16px;
}
h2 {
  margin: 0;
  font-size: 20px;
}
h3 {
  margin: 20px 0 6px;
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0.06em;
  text-transform: uppercase;
  color: var(--frk-ink-muted);
}
.controls {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding: 4px 12px 8px;
}
.field input,
.field select {
  height: 30px;
  box-sizing: border-box;
  padding: 0 8px;
  font: inherit;
  color: inherit;
  background: var(--frk-paper);
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
}
.field input {
  width: 200px;
}
.field input:focus-visible,
.field select:focus-visible,
.check input:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 1px;
}
.check {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
}
.count {
  margin: 0;
  padding: 0 12px 6px;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.chip {
  margin: 0;
  padding: 4px 12px 8px;
  font-size: 13px;
}
.rows {
  list-style: none;
  margin: 0;
  padding: 0;
}
.row {
  all: unset;
  box-sizing: border-box;
  width: 100%;
  display: grid;
  grid-template-columns: 1fr auto;
  grid-template-areas: 'who last' 'vol vol';
  gap: 0 8px;
  padding: 8px 12px;
  cursor: pointer;
  border-bottom: 1px solid var(--frk-hairline);
}
.row:hover {
  background: var(--frk-hover);
}
.row[aria-current='true'] {
  background: var(--frk-select);
}
.row:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: -2px;
}
.who {
  grid-area: who;
  min-width: 0;
  display: flex;
  flex-direction: column;
}
.name {
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.vip {
  font-size: 11px;
  font-weight: 700;
  color: var(--frk-pending);
}
.addr {
  margin: 0;
  font-size: 12px;
  color: var(--frk-ink-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.vol {
  grid-area: vol;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.last {
  grid-area: last;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.more {
  all: unset;
  margin: 8px 12px;
  padding: 4px 8px;
  cursor: pointer;
  color: var(--frk-registered);
  text-decoration: underline;
}
.more:focus-visible,
.link:focus-visible,
.back:focus-visible,
.act:focus-visible,
.vipbtn:focus-visible,
.seg button:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.link {
  all: unset;
  cursor: pointer;
  font-size: 13px;
  color: var(--frk-registered);
  text-decoration: underline;
  margin-left: 6px;
}
.back {
  all: unset;
  display: none;
  cursor: pointer;
  margin-bottom: 8px;
  color: var(--frk-registered);
  text-decoration: underline;
}
.problem,
.empty {
  margin: 0;
  padding: 8px 12px;
  font-size: 13px;
}
.problem {
  color: var(--frk-franked);
}
.empty,
.muted,
.note,
.legend {
  color: var(--frk-ink-muted);
}
.note {
  margin: 4px 0;
  font-size: 12px;
}
.lead {
  font-size: 15px;
}
.seg {
  display: flex;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  overflow: hidden;
}
.seg button {
  all: unset;
  padding: 2px 10px;
  height: 24px;
  box-sizing: border-box;
  font-size: 12px;
  cursor: pointer;
  color: var(--frk-ink-muted);
}
.seg button:hover {
  background: var(--frk-hover);
}
.seg button[aria-pressed='true'] {
  background: var(--frk-select);
  color: var(--frk-registered);
}
.vipbtn {
  all: unset;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  margin-top: 8px;
  padding: 4px 10px;
  cursor: pointer;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
}
.vipbtn:hover {
  background: var(--frk-hover);
}
.vipbtn[aria-pressed='true'] {
  background: var(--frk-select);
  color: var(--frk-pending);
  font-weight: 600;
}
.vipbtn svg {
  width: 18px;
  height: 18px;
  fill: currentColor;
}
.actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin: 12px 0;
}
.act {
  all: unset;
  padding: 4px 10px;
  cursor: pointer;
  font-size: 13px;
  color: var(--frk-registered);
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
}
.act:hover {
  background: var(--frk-hover);
}
.facts {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
  gap: 10px 16px;
  margin: 12px 0 0;
}
.facts dt {
  font-size: 11px;
  color: var(--frk-ink-muted);
}
.facts dd {
  margin: 0;
  font-weight: 600;
}
.facts .muted {
  font-weight: 400;
}
.spark {
  width: 100%;
  max-width: 560px;
  height: 84px;
  display: block;
}
.spark .recv,
.key.recv {
  fill: var(--frk-hue-1);
  background: var(--frk-hue-1);
}
.spark .sent,
.key.sent {
  fill: var(--frk-hue-2);
  background: var(--frk-hue-2);
}
.key {
  display: inline-block;
  width: 10px;
  height: 10px;
  margin: 0 4px 0 8px;
  border-radius: 2px;
}
.legend {
  margin: 4px 0 0;
  font-size: 12px;
}
.plain {
  margin: 0;
  padding: 0 0 0 18px;
}
@media (max-width: 900px) {
  .listcol {
    width: 100%;
    border-right: 0;
  }
  .listcol.hidden {
    display: none;
  }
  .card {
    padding: 12px;
  }
  .idle {
    display: none;
  }
  .back {
    display: inline-block;
  }
}
</style>
