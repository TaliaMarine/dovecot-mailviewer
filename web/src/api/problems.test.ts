import { describe as suite, expect, it } from 'vitest'
import { describe, needsConnect, problemOf } from './problems'

suite('problems', () => {
  it('reads the slug from the type', () => {
    expect(problemOf({ type: 'about:blank#mailbox-login-failed', status: 409, detail: 'x' })).toEqual({ slug: 'mailbox-login-failed', status: 409, detail: 'x' })
  })

  it('copes with errors that are not ours', () => {
    expect(problemOf(undefined).slug).toBe('unknown')
    expect(problemOf('boom').slug).toBe('unknown')
    expect(problemOf({ type: 'about:blank', status: 422 }).slug).toBe('validation')
    expect(problemOf({}, new Response(null, { status: 502 })).status).toBe(502)
    expect(problemOf({ type: 5, status: 'x', detail: {} })).toEqual({ slug: 'unknown', status: 0, detail: '' })
  })

  it("shows the mail server's own words for a refused login, and nothing else from the server", () => {
    expect(describe({ slug: 'mailbox-login-refused', status: 422, detail: 'The mail server refused this login: Authentication failed.' })).toContain('Authentication failed.')
    // other details are never shown as they are: the wording is ours
    expect(describe({ slug: 'mailbox-unreachable', status: 502, detail: 'dial tcp 10.0.0.5: i/o timeout' })).not.toContain('10.0.0.5')
  })

  it('has plain wording for every slug the server can send and a fallback for the rest', () => {
    for (const slug of ['mailbox-not-connected', 'mailbox-login-failed', 'mailbox-unreachable', 'mailbox-server-busy', 'mailbox-different', 'mailbox-in-use',
      'mailbox-not-found', 'message-not-found', 'mailbox-changed', 'message-too-large', 'too-many-attempts', 'csrf', 'unauthenticated', 'internal']) {
      expect(describe({ slug, status: 400, detail: '' }).length, slug).toBeGreaterThan(10)
    }
    expect(describe({ slug: 'unknown', status: 500, detail: 'stack trace' })).not.toContain('stack')
    expect(describe({ slug: 'validation', status: 422, detail: '' })).toMatch(/try again/i)
  })

  it('knows when to send the person to connect their mailbox', () => {
    expect(needsConnect({ slug: 'mailbox-not-connected', status: 409, detail: '' })).toBe('not-connected')
    expect(needsConnect({ slug: 'mailbox-login-failed', status: 409, detail: '' })).toBe('failed')
    expect(needsConnect({ slug: 'mailbox-unreachable', status: 502, detail: '' })).toBeNull()
  })
})
