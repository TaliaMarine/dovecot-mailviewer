import type { Token, TokenRestrictions } from './useTokens'

/** What a scope is called in the lists and on the chips. The server's description goes with it in the form. */
const SCOPE_LABELS: Record<string, string> = {
  'mail:search': 'Search',
  'mail:read': 'Read messages',
  'mail:attachments': 'Attachments',
  'mail:export': 'Export',
  'organize:write': 'Organize',
}
export const scopeLabel = (name: string): string => SCOPE_LABELS[name] ?? name

/** The scope that lets a client change what the app keeps about mail. It is never ticked for the person. */
export const ORGANIZE_SCOPE = 'organize:write'

/** The bundles of docs/spec/06 §2, for when the app has not read them. */
export const BUNDLE_NAMES = ['security', 'notifications', 'newsletters', 'receipts', 'outreach', 'calendar', 'personal', 'human'] as const

/** The lifetimes the form offers first, in days. */
export const LIFETIMES = [7, 30, 90] as const

const plural = (n: number, one: string, many = `${one}s`) => `${n.toLocaleString('en')} ${n === 1 ? one : many}`

/** How long until `at`, or since it, as "in 23 days" or "5 minutes ago". */
export function relative(at: string | Date, now: number): string {
  const ms = new Date(at).getTime() - now
  const abs = Math.abs(ms)
  const m = Math.floor(abs / 60_000)
  const h = Math.floor(abs / 3_600_000)
  const d = Math.round(abs / 86_400_000) // to the nearest day: a token made for 30 days says 30
  const span = abs < 60_000 ? '' : m < 60 ? plural(m, 'minute') : h < 48 ? plural(h, 'hour') : plural(d, 'day')
  if (!span) return ms < 0 ? 'just now' : 'in less than a minute'
  return ms < 0 ? `${span} ago` : `in ${span}`
}

/** "expires in 23 days", "expired", "revoked" or "never expires": the state of a token in words. */
export function expiryText(t: Pick<Token, 'expires_at' | 'revoked_at'>, now: number): string {
  if (t.revoked_at) return 'revoked'
  if (!t.expires_at) return 'never expires'
  if (new Date(t.expires_at).getTime() <= now) return 'expired'
  return `expires ${relative(t.expires_at, now)}`
}

export const isLive = (t: Pick<Token, 'expires_at' | 'revoked_at'>, now: number): boolean => !t.revoked_at && (!t.expires_at || new Date(t.expires_at).getTime() > now)

const list = (names: readonly string[]) => names.map((n) => `“${n}”`).join(', ')

/** What a token may see, as sentences. An empty list means it is not limited. */
export function restrictionWords(r: TokenRestrictions): string[] {
  const out: string[] = []
  if (r.lenses?.length) out.push(`Only what ${r.lenses.length === 1 ? 'the lens' : 'these lenses'} ${list(r.lenses)} ${r.lenses.length === 1 ? 'shows' : 'show'}`)
  if (r.mailboxes?.length) out.push(`Only ${r.mailboxes.length === 1 ? 'the folder' : 'these folders'} ${list(r.mailboxes)}`)
  if (r.cases?.length) out.push(`Only ${r.cases.length === 1 ? 'the case' : 'these cases'} ${list(r.cases)}`)
  if (r.exclude_bundles?.length) out.push(`Nothing in ${r.exclude_bundles.length === 1 ? 'the bundle' : 'the bundles'} ${list(r.exclude_bundles)}`)
  if (r.not_before) out.push(`Nothing from before ${r.not_before}`)
  return out
}

/** The address of the MCP endpoint that a client is told to use. */
export const endpointUrl = (url: string | undefined, origin: string = globalThis.location?.origin ?? ''): string => url || `${origin}/mcp`

export interface Snippets {
  json: string
  cli: string
  curl: string
}

/** Ready-made settings for MCP clients, with the secret in them. */
export function snippets(url: string, secret: string): Snippets {
  return {
    json: JSON.stringify({ mcpServers: { franking: { type: 'http', url, headers: { Authorization: `Bearer ${secret}` } } } }, null, 2),
    cli: `claude mcp add --transport http franking ${url} --header "Authorization: Bearer ${secret}"`,
    curl: [
      `curl -sS ${url} \\`,
      `  -H "Authorization: Bearer ${secret}" \\`,
      `  -H "Content-Type: application/json" \\`,
      `  -H "Accept: application/json, text/event-stream" \\`,
      `  -H "Mcp-Method: tools/list" \\`,
      `  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'`,
    ].join('\n'),
  }
}
