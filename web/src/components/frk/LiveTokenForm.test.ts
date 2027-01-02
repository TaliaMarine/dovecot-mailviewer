import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import LiveTokenForm from './LiveTokenForm.vue'
import type { Token, TokenOptions } from '@/composables/useTokens'

const options = (extra: Partial<TokenOptions> = {}): TokenOptions => ({
  enabled: true,
  max_lifetime_days: 365,
  allow_no_expiry: false,
  scopes: [
    { name: 'mail:search', description: 'Search, and list lenses.', default: true },
    { name: 'mail:read', description: 'Read whole messages.', default: true },
    { name: 'mail:attachments', description: 'List attachments.', default: false },
    // A server that got this wrong must not make the box ticked.
    { name: 'organize:write', description: 'Add and take off tags.', default: true },
  ],
  ...extra,
})
const common = { lenses: ['Work', 'Bills'], folders: ['INBOX', 'Archive'], cases: ['Landlord'], bundles: ['security', 'newsletters'], busy: false, problem: '' }
const token = (extra: Partial<Token> = {}): Token => ({ id: 1, name: 'Laptop', prefix: 'frk_pat_ab12', scopes: ['mail:search', 'mail:read'], restrictions: {}, created_at: '2027-01-01T00:00:00Z', ...extra })

const box = (w: ReturnType<typeof mount>, scope: string) => w.find<HTMLInputElement>(`input[type="checkbox"][value="${scope}"]`)

describe('the form for a new token', () => {
  it('ticks the default scopes and never organize:write, and says what that scope does', () => {
    const w = mount(LiveTokenForm, { props: { options: options(), ...common } })
    expect(box(w, 'mail:search').element.checked).toBe(true)
    expect(box(w, 'mail:read').element.checked).toBe(true)
    expect(box(w, 'mail:attachments').element.checked).toBe(false)
    expect(box(w, 'organize:write').element.checked).toBe(false)
    expect(w.text()).toContain('lets the client add tags and put messages in cases; it never changes your mail server')
    expect(w.text()).toContain('Search, and list lenses.')
  })

  it('keeps the restrictions collapsed until they are asked for', () => {
    const w = mount(LiveTokenForm, { props: { options: options(), ...common } })
    expect(w.find('details').attributes('open')).toBeUndefined()
    expect(w.find('summary').text()).toContain('Limit what this token can see')
  })

  it('offers 7, 30 and 90 days and a custom number, and no end only when the administrator allows it', async () => {
    const w = mount(LiveTokenForm, { props: { options: options(), ...common } })
    expect(w.findAll('input[type="radio"]').map((r) => r.attributes('value'))).toEqual(['7', '30', '90', 'custom'])
    const w2 = mount(LiveTokenForm, { props: { options: options({ allow_no_expiry: true, max_lifetime_days: 60 }), ...common } })
    expect(w2.findAll('input[type="radio"]').map((r) => r.attributes('value'))).toEqual(['7', '30', 'custom', 'none'])
    expect(w2.find('input[type="number"]').attributes('max')).toBe('60')
  })

  it('will not submit without a name or a scope, or with a lifetime beyond the maximum', async () => {
    const w = mount(LiveTokenForm, { props: { options: options({ max_lifetime_days: 100 }), ...common } })
    const submit = () => w.find<HTMLButtonElement>('button[type="submit"]')
    expect(submit().element.disabled).toBe(true)
    expect(w.text()).toContain('Give the token a name.')
    await w.find('input[type="text"]').setValue('Laptop')
    expect(submit().element.disabled).toBe(false)
    await box(w, 'mail:search').setValue(false)
    await box(w, 'mail:read').setValue(false)
    expect(submit().element.disabled).toBe(true)
    expect(w.text()).toContain('Choose at least one scope.')
    await box(w, 'mail:read').setValue(true)
    await w.find('input[value="custom"]').setValue(true)
    await w.find('input[type="number"]').setValue(101)
    expect(submit().element.disabled).toBe(true)
    expect(w.text()).toContain('Choose a lifetime of 1 to 100 days.')
  })

  it('sends the name, the scopes in the server’s order, the restrictions and the lifetime', async () => {
    const w = mount(LiveTokenForm, { props: { options: options(), ...common } })
    await w.find('input[type="text"]').setValue('  Claude Code  ')
    await box(w, 'organize:write').setValue(true)
    await w.find('input[value="90"]').setValue(true)
    await w.find('details summary').trigger('click')
    const tick = (label: string) => w.findAll('label.choice').find((l) => l.text() === label)!.find('input').setValue(true)
    await tick('Work')
    await tick('INBOX')
    await tick('security')
    await w.find('input[type="date"]').setValue('2024-01-01')
    await w.find('form').trigger('submit')
    expect(w.emitted('create')).toEqual([
      [{ name: 'Claude Code', scopes: ['mail:search', 'mail:read', 'organize:write'], restrictions: { lenses: ['Work'], mailboxes: ['INBOX'], exclude_bundles: ['security'], not_before: '2024-01-01' }, expires_in_days: 90 }],
    ])
  })

  it('sends 0 days for a token with no end', async () => {
    const w = mount(LiveTokenForm, { props: { options: options({ allow_no_expiry: true }), ...common } })
    await w.find('input[type="text"]').setValue('Forever')
    await w.find('input[value="none"]').setValue(true)
    await w.find('form').trigger('submit')
    expect((w.emitted('create')![0]![0] as { expires_in_days: number }).expires_in_days).toBe(0)
  })

  it('shows a problem from the server', () => {
    const w = mount(LiveTokenForm, { props: { options: options(), ...common, problem: 'There are too many tokens.' } })
    expect(w.find('[role="alert"]').text()).toBe('There are too many tokens.')
  })
})

describe('the form for an existing token', () => {
  it('offers only the scopes the token has, and shows its restriction as a search, read only', () => {
    const w = mount(LiveTokenForm, { props: { options: options(), token: token({ restrictions: { exclude_bundles: ['security'] }, restriction_query: '-bundle:"security"' }), ...common } })
    expect(w.findAll('input[type="checkbox"][value^="mail:"], input[type="checkbox"][value^="organize:"]').map((c) => c.attributes('value'))).toEqual(['mail:search', 'mail:read'])
    expect(w.text()).toContain('Scopes can only be taken away')
    expect(w.find('code.query').text()).toBe('-bundle:"security"')
    expect(w.find('details').attributes('open')).toBeDefined()
    expect(w.find('input[type="radio"]').exists()).toBe(false)
    expect(w.find('button[type="submit"]').text()).toBe('Save the changes')
  })

  it('sends fewer scopes only when some were taken away, and all restrictions as they are now', async () => {
    const t = token({ restrictions: { lenses: ['Gone lens'], not_before: '2024-01-01' } })
    const w = mount(LiveTokenForm, { props: { options: options(), token: t, ...common } })
    // A lens that no longer exists is still listed, so that it can be taken off.
    expect(w.text()).toContain('Gone lens')
    await w.find('form').trigger('submit')
    expect(w.emitted('save')![0]).toEqual([{ name: 'Laptop', restrictions: { lenses: ['Gone lens'], not_before: '2024-01-01' } }])
    await box(w, 'mail:read').setValue(false)
    await w.find('form').trigger('submit')
    expect(w.emitted('save')![1]).toEqual([{ name: 'Laptop', scopes: ['mail:search'], restrictions: { lenses: ['Gone lens'], not_before: '2024-01-01' } }])
  })

  it('clears the restrictions when they are all taken off', async () => {
    const w = mount(LiveTokenForm, { props: { options: options(), token: token({ restrictions: { cases: ['Landlord'] } }), ...common } })
    await w.findAll('label.choice').find((l) => l.text() === 'Landlord')!.find('input').setValue(false)
    await w.find('form').trigger('submit')
    expect(w.emitted('save')![0]).toEqual([{ name: 'Laptop', restrictions: {} }])
  })
})
