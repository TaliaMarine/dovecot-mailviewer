// Deterministic mock mailbox for the clickable prototype (20 P0, G-36).
// None of this is real data and none of it talks to a server.

export type BundleKey = 'human' | 'newsletters' | 'receipts' | 'notifications' | 'travel'

export const BUNDLES: readonly { key: BundleKey; label: string }[] = [
  { key: 'human', label: 'Human' },
  { key: 'newsletters', label: 'Newsletters' },
  { key: 'receipts', label: 'Receipts' },
  { key: 'notifications', label: 'Notifications' },
  { key: 'travel', label: 'Travel' },
]

export interface Attachment {
  name: string
  size: number
}

export interface Msg {
  id: number
  fromName: string
  fromEmail: string
  subject: string
  snippet: string
  /** epoch ms, UTC */
  date: number
  bundle: BundleKey
  /** server state at load time. The prototype's read state is app-only (G-03a). */
  unread: boolean
  attachments: Attachment[]
  mailbox: string
  /** messages in the thread, including this one */
  thread: number
  tags: string[]
}

export const MAILBOXES = ['INBOX', 'Archive', 'Projects/Ghent', 'Projects/Tax', 'Receipts'] as const

function mulberry32(seed: number) {
  let a = seed
  return () => {
    a = (a + 0x6d2b79f5) | 0
    let t = Math.imul(a ^ (a >>> 15), 1 | a)
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

interface Sender {
  name: string
  email: string
}

const SENDERS: Record<BundleKey, Sender[]> = {
  human: [
    { name: 'Jan Peeters', email: 'jan.peeters@acme.be' },
    { name: 'Marie Dubois', email: 'marie@dubois-archi.be' },
    { name: 'Tom Willems', email: 'tom.willems@gmail.example' },
    { name: 'Sofie Claes', email: 'sofie.claes@studio-claes.example' },
    { name: 'Lucas Maes', email: 'lucas.maes@uni-gent.example' },
    { name: 'Nadia El Amrani', email: 'nadia@elamrani.example' },
    { name: 'Pieter Janssens', email: 'p.janssens@bouwwerken.example' },
    { name: 'Anke Verstraeten', email: 'anke@verstraeten.example' },
  ],
  newsletters: [
    { name: 'The Weekly Digest', email: 'news@weekly-digest.example' },
    { name: 'Rustacean Station', email: 'hello@rustacean.example' },
    { name: 'Gardening Monthly', email: 'letters@gardening-monthly.example' },
    { name: 'Vue Weekly', email: 'editor@vue-weekly.example' },
  ],
  receipts: [
    { name: 'Coolblue', email: 'orders@coolblue.example' },
    { name: 'Proximus', email: 'billing@proximus.example' },
    { name: 'Engie Electrabel', email: 'factuur@engie.example' },
    { name: 'Bol.com', email: 'noreply@bol.example' },
  ],
  notifications: [
    { name: 'GitHub', email: 'notifications@github.example' },
    { name: 'Authentik', email: 'noreply@sso.example' },
    { name: 'Dovecot Quota', email: 'postmaster@mail.example' },
    { name: 'Calendar', email: 'calendar-noreply@cal.example' },
  ],
  travel: [
    { name: 'NMBS / SNCB', email: 'tickets@nmbs.example' },
    { name: 'Brussels Airlines', email: 'booking@brusselsair.example' },
    { name: 'Booking Desk', email: 'confirm@bookingdesk.example' },
  ],
}

const SUBJECTS: Record<BundleKey, string[]> = {
  human: [
    'Re: Ghent renovation – invoice {n}',
    'Planning for next week',
    'Quick question about the contract',
    'Fwd: Offer {n} for the extension',
    'Dinner on Friday?',
    'Re: Meeting notes {n}',
    'Photos from the weekend',
    'Can you review this draft?',
    'Delivery update – week {n}',
    'Thanks!',
  ],
  newsletters: ['Issue #{n}: what shipped this month', 'Your weekly reading list', 'This week in review (#{n})', 'New: tips for spring'],
  receipts: ['Your order #{n} is confirmed', 'Invoice {n} for your subscription', 'Payment received – thank you', 'Your monthly statement is ready'],
  notifications: ['[frk] Build {n} passed', 'New sign-in to your account', 'Your mailbox is at {n}% of its quota', 'Reminder: Event tomorrow at 10:00'],
  travel: ['Your tickets for {n} March', 'Check-in opens for flight SN{n}', 'Booking confirmation {n}', 'Platform change for your train'],
}

const SNIPPETS: Record<BundleKey, string[]> = {
  human: [
    'Final amount €12,480 incl. VAT. Let me know if the payment date works for you before Friday.',
    'I attached the latest version, mostly small edits to section 3. Could you have a look?',
    'Sounds good to me. I will send over the remaining documents tomorrow morning.',
    'Just checking in on the schedule. The contractor says the delivery slips by a week.',
  ],
  newsletters: ['In this issue: three releases worth your time, one deep dive, and the usual links.', 'Read online if this does not render correctly. Unsubscribe at any time.'],
  receipts: ['Thank you for your purchase. Your invoice is attached as a PDF. Total: €{n}.', 'The amount will be debited from your account on the due date.'],
  notifications: ['A new sign-in from a Firefox browser on macOS was detected.', 'All checks have passed on main. View the run for details.'],
  travel: ['Your e-ticket is attached. Please be at the platform ten minutes before departure.', 'Online check-in is now open for your flight.'],
}

/** Rows that exercise layout limits (12 §10 stress data). They are always present. */
const STRESS: { subject: string; fromName: string; fromEmail: string; bundle: BundleKey; snippet: string; daysAgo: number }[] = [
  {
    subject:
      'Re: Re: Fwd: Re: Extremely long subject line that keeps going to prove truncation works and does not push the date column out of the row or break the layout at any width',
    fromName: 'Alexandra Konstantinopoulos-Vandenbroeck',
    fromEmail: 'a.konstantinopoulos-vandenbroeck@very-long-domain-name-for-testing.example',
    bundle: 'human',
    snippet: 'Names and subjects over one hundred characters must truncate with an ellipsis and keep the date visible.',
    daysAgo: 2,
  },
  { subject: '🎉 Lunch tomorrow? 🍕🍕', fromName: 'Emma 🌸', fromEmail: 'emma@example.example', bundle: 'human', snippet: 'Emoji in subjects and names must align on the baseline.', daysAgo: 3 },
  { subject: '請確認發票 3 的付款日期', fromName: '王小明', fromEmail: 'xiaoming.wang@example.example', bundle: 'human', snippet: 'CJK text without spaces must not overflow its row.', daysAgo: 4 },
  { subject: 'فاتورة رقم 3 – يرجى التأكيد', fromName: 'خالد الراشد', fromEmail: 'khaled@example.example', bundle: 'human', snippet: 'Right-to-left text keeps its own direction inside an LTR row.', daysAgo: 5 },
]

export const NOW = Date.UTC(2026, 11, 5, 12, 0, 0)
const START = Date.UTC(2012, 2, 1)
const DAY = 86_400_000

function pick<T>(r: () => number, xs: readonly T[]): T {
  return xs[Math.floor(r() * xs.length)] as T
}

function fill(s: string, n: number): string {
  return s.replaceAll('{n}', String(n))
}

export function generateMailbox(count = 12_000, seed = 42): Msg[] {
  const r = mulberry32(seed)
  const out: Msg[] = []
  const weights: [BundleKey, number][] = [
    ['human', 0.34],
    ['newsletters', 0.22],
    ['receipts', 0.12],
    ['notifications', 0.26],
    ['travel', 0.06],
  ]
  const pickBundle = (): BundleKey => {
    let u = r()
    for (const [k, w] of weights) {
      if ((u -= w) < 0) return k
    }
    return 'human'
  }

  const make = (id: number, date: number, bundle: BundleKey, sender?: Sender, subject?: string): Msg => {
    const s = sender ?? pick(r, SENDERS[bundle])
    const n = 1 + Math.floor(r() * 480)
    const hasAtt = bundle === 'receipts' ? r() < 0.9 : bundle === 'human' ? r() < 0.3 : bundle === 'travel' ? r() < 0.8 : r() < 0.03
    const attachments: Attachment[] = hasAtt
      ? [{ name: bundle === 'receipts' ? `invoice_${n}.pdf` : bundle === 'travel' ? `ticket_${n}.pdf` : pick(r, ['draft.docx', 'photos.zip', 'scan.pdf', 'budget.xlsx']), size: 20_000 + Math.floor(r() * 900_000) }]
      : []
    const ageDays = (NOW - date) / DAY
    return {
      id,
      fromName: s.name,
      fromEmail: s.email,
      subject: subject ?? fill(pick(r, SUBJECTS[bundle]), n),
      snippet: fill(pick(r, SNIPPETS[bundle]), 20 + Math.floor(r() * 400)),
      date,
      bundle,
      unread: ageDays < 45 ? r() < 0.35 : r() < 0.015,
      attachments,
      mailbox: bundle === 'receipts' && r() < 0.5 ? 'Receipts' : bundle === 'human' && r() < 0.15 ? pick(r, ['Projects/Ghent', 'Projects/Tax', 'Archive']) : ageDays > 400 && r() < 0.5 ? 'Archive' : 'INBOX',
      thread: bundle === 'human' ? 1 + Math.floor(r() ** 3 * 14) : 1,
      tags: [],
    }
  }

  const spike = 450
  for (let i = 0; i < count - spike - STRESS.length; i++) {
    const date = START + (NOW - START - 6 * DAY) * r() ** 0.5
    out.push(make(0, date, pickBundle()))
  }
  // A burst of project mail in spring 2025, so the scrubber has something to show.
  const burstStart = Date.UTC(2025, 1, 10)
  const burstEnd = Date.UTC(2025, 4, 20)
  for (let i = 0; i < spike; i++) {
    const date = burstStart + (burstEnd - burstStart) * (0.5 + (r() - r()) / 2)
    const jan = r() < 0.6
    out.push(
      make(0, date, 'human', jan ? { name: 'Jan Peeters', email: 'jan.peeters@acme.be' } : undefined, jan ? fill(pick(r, ['Re: Ghent renovation – invoice {n}', 'Delivery update – week {n}', 'Offer {n} for the extension']), 1 + Math.floor(r() * 9)) : undefined),
    )
  }
  for (const s of STRESS) out.push({ ...make(0, NOW - s.daysAgo * DAY, s.bundle, { name: s.fromName, email: s.fromEmail }, s.subject), snippet: s.snippet, unread: true })

  out.sort((a, b) => b.date - a.date)
  out.forEach((m, i) => {
    m.id = i + 1
    if (m.tags.length === 0 && m.bundle === 'receipts' && m.date > Date.UTC(2025, 0, 1) && r() < 0.5) m.tags.push('2025-taxes')
  })
  return out
}

// ---- message bodies -------------------------------------------------------------------------

export function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`
}

const esc = (s: string) => s.replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' })[c] as string)

/**
 * Body HTML for the prototype. In the real app this arrives sanitised from the server (04 §5)
 * and is sanitised again in the browser. The links and the remote-image block let the reader
 * show its link-destination chip and the "load images" flow.
 */
export function bodyHtml(m: Msg): string {
  const first = m.fromName.split(' ')[0] ?? m.fromName
  const dateStr = new Date(m.date).toUTCString().slice(0, 16)
  const link = (href: string, text: string) => `<a href="${esc(href)}">${esc(text)}</a>`
  switch (m.bundle) {
    case 'human':
      return `<p>Hi,</p><p>${esc(m.snippet)}</p><p>I also put the details in ${link('https://acme.be.example/projects/ghent', 'the project page')}. Tell me if anything looks off.</p><p>Thanks,<br>${esc(first)}</p>
<blockquote><p>On ${dateStr}, you wrote:</p><p>Thanks for the quick update. Could you send the revised figures and confirm the schedule?</p><blockquote><p>Earlier in the thread: the contractor has not confirmed the delivery date yet.</p></blockquote></blockquote>`
    case 'receipts':
      return `<h2>Thank you for your order</h2><p>${esc(m.snippet)}</p><table><thead><tr><th>Item</th><th>Qty</th><th>Amount</th></tr></thead><tbody><tr><td>Subscription</td><td>1</td><td>€ 24,00</td></tr><tr><td>VAT 21%</td><td></td><td>€ 5,04</td></tr><tr><td><strong>Total</strong></td><td></td><td><strong>€ 29,04</strong></td></tr></tbody></table><p>${link('https://shop.example/orders/status', 'View your order')}</p>`
    case 'newsletters':
      return `<h2>${esc(m.subject)}</h2><div data-remote-image>Header image (remote)</div><p>${esc(m.snippet)}</p><ul><li>${link('https://example.example/a', 'A release worth your time')}</li><li>${link('https://example.example/b', 'A deep dive into parsing')}</li><li>${link('https://example.example/c', 'The usual links')}</li></ul><p><small>You are receiving this because you subscribed. ${link('https://example.example/unsubscribe', 'Unsubscribe')}.</small></p>`
    case 'notifications':
      return `<p>${esc(m.snippet)}</p><p>${link('https://github.example/run/123', 'View details')}</p><p><small>You are receiving this because you are subscribed to this thread.</small></p>`
    case 'travel':
      return `<h2>Your journey</h2><p>${esc(m.snippet)}</p><table><tr><th>Departure</th><td>Gent-Sint-Pieters 08:12</td></tr><tr><th>Arrival</th><td>Brussel-Zuid 08:48</td></tr></table>`
  }
}

// ---- query (prototype subset of the real language, 05 §1) -------------------------------------

export interface Chip {
  key: string
  value: string
  negate: boolean
}

export const CHIP_KEYS = ['from', 'has', 'date', 'is', 'bundle', 'in', 'tag'] as const

export function parseToken(raw: string): Chip | null {
  const m = /^(-?)([a-z]+):(.+)$/i.exec(raw)
  if (!m) return null
  const key = (m[2] as string).toLowerCase()
  if (!(CHIP_KEYS as readonly string[]).includes(key)) return null
  return { key, value: m[3] as string, negate: m[1] === '-' }
}

export function chipText(c: Chip): string {
  return `${c.negate ? '-' : ''}${c.key}:${c.value}`
}

function chipMatches(m: Msg, c: Chip, isRead: (m: Msg) => boolean): boolean {
  const v = c.value.toLowerCase()
  switch (c.key) {
    case 'from':
      return m.fromEmail.toLowerCase().includes(v.replace(/^@/, '')) || m.fromName.toLowerCase().includes(v)
    case 'has':
      return v === 'attachment' ? m.attachments.length > 0 : m.attachments.some((a) => a.name.toLowerCase().endsWith('.' + v))
    case 'date':
      return new Date(m.date).toISOString().startsWith(v)
    case 'is':
      return v === 'unread' ? !isRead(m) : v === 'read' ? isRead(m) : false
    case 'bundle':
      return m.bundle === v
    case 'in':
      return m.mailbox.toLowerCase() === v || m.mailbox.toLowerCase().startsWith(v + '/')
    case 'tag':
      return m.tags.some((t) => t.toLowerCase() === v)
    default:
      return true
  }
}

export function runQuery(all: readonly Msg[], chips: readonly Chip[], text: string, isRead: (m: Msg) => boolean): Msg[] {
  const words = text.toLowerCase().split(/\s+/).filter(Boolean)
  return all.filter((m) => {
    for (const c of chips) if (chipMatches(m, c, isRead) === c.negate) return false
    if (words.length) {
      const hay = `${m.subject} ${m.fromName} ${m.fromEmail} ${m.snippet}`.toLowerCase()
      for (const w of words) if (!hay.includes(w)) return false
    }
    return true
  })
}
