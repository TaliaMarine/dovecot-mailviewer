import { describe, expect, it } from 'vitest'
import { endpointUrl, expiryText, isLive, relative, restrictionWords, scopeLabel, snippets } from './tokenText'

const NOW = Date.parse('2027-01-10T12:00:00Z')
const at = (ms: number) => new Date(NOW + ms).toISOString()
const DAY = 86_400_000

describe('expiry', () => {
  it('counts down in days, then hours', () => {
    expect(expiryText({ expires_at: at(23 * DAY + 3600_000) }, NOW)).toBe('expires in 23 days')
    expect(expiryText({ expires_at: at(30 * DAY - 2000) }, NOW)).toBe('expires in 30 days')
    expect(expiryText({ expires_at: at(DAY + 3600_000) }, NOW)).toBe('expires in 25 hours')
    expect(expiryText({ expires_at: at(3 * 3600_000) }, NOW)).toBe('expires in 3 hours')
    expect(expiryText({ expires_at: at(1 * DAY * 3) }, NOW)).toBe('expires in 3 days')
  })
  it('says expired, revoked, and never', () => {
    expect(expiryText({ expires_at: at(-1000) }, NOW)).toBe('expired')
    expect(expiryText({ expires_at: at(DAY), revoked_at: at(-1000) }, NOW)).toBe('revoked')
    expect(expiryText({}, NOW)).toBe('never expires')
  })
  it('knows a live token', () => {
    expect(isLive({}, NOW)).toBe(true)
    expect(isLive({ expires_at: at(-1) }, NOW)).toBe(false)
    expect(isLive({ revoked_at: at(-1) }, NOW)).toBe(false)
  })
})

describe('relative time', () => {
  it('reads both ways', () => {
    expect(relative(at(-30_000), NOW)).toBe('just now')
    expect(relative(at(-5 * 60_000), NOW)).toBe('5 minutes ago')
    expect(relative(at(-1 * 3600_000), NOW)).toBe('1 hour ago')
    expect(relative(at(-5 * DAY), NOW)).toBe('5 days ago')
  })
})

describe('what a token may see, in words', () => {
  it('is empty without restrictions', () => expect(restrictionWords({})).toEqual([]))
  it('names each restriction', () => {
    expect(restrictionWords({ lenses: ['Work'], mailboxes: ['INBOX', 'Archive'], cases: ['Landlord'], exclude_bundles: ['security'], not_before: '2024-01-01' })).toEqual([
      'Only what the lens “Work” shows',
      'Only these folders “INBOX”, “Archive”',
      'Only the case “Landlord”',
      'Nothing in the bundle “security”',
      'Nothing from before 2024-01-01',
    ])
  })
})

describe('scopes', () => {
  it('have plain labels, and an unknown one keeps its name', () => {
    expect(scopeLabel('mail:read')).toBe('Read messages')
    expect(scopeLabel('reports:read')).toBe('reports:read')
  })
})

describe('client settings', () => {
  it('use the address the server gave, or this origin plus /mcp', () => {
    expect(endpointUrl('https://mcp.example.test/mcp', 'https://app.test')).toBe('https://mcp.example.test/mcp')
    expect(endpointUrl('', 'https://app.test')).toBe('https://app.test/mcp')
    expect(endpointUrl(undefined, 'https://app.test')).toBe('https://app.test/mcp')
  })
  it('put the secret in each snippet', () => {
    const s = snippets('https://app.test/mcp', 'frk_pat_secret')
    expect(JSON.parse(s.json)).toEqual({ mcpServers: { franking: { type: 'http', url: 'https://app.test/mcp', headers: { Authorization: 'Bearer frk_pat_secret' } } } })
    expect(s.cli).toBe('claude mcp add --transport http franking https://app.test/mcp --header "Authorization: Bearer frk_pat_secret"')
    expect(s.curl).toContain('"Authorization: Bearer frk_pat_secret"')
    expect(s.curl).toContain('"method":"tools/list"')
    expect(s.curl.startsWith('curl -sS https://app.test/mcp')).toBe(true)
  })
})
