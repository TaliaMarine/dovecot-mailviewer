import { describe, expect, it } from 'vitest'
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'
import { categorical, contrast, inkMuted, mix, tokens, type ThemeName } from './tokens'

const names = Object.keys(tokens) as ThemeName[]

describe.each(names)('%s contrast', (name) => {
  const t = tokens[name]

  it('body text is >= 4.5:1 on paper and frame', () => {
    expect(contrast(t.ink, t.paper)).toBeGreaterThanOrEqual(4.5)
    expect(contrast(t.ink, t.frame)).toBeGreaterThanOrEqual(4.5)
  })

  it('secondary text (a tint of ink) is >= 4.5:1 on paper and frame', () => {
    expect(contrast(inkMuted(t), t.paper)).toBeGreaterThanOrEqual(4.5)
    expect(contrast(inkMuted(t, t.frame), t.frame)).toBeGreaterThanOrEqual(4.5)
  })

  it.each(['registered', 'franked', 'pending'] as const)('%s works as text and as a UI colour on paper and frame', (k) => {
    expect(contrast(t[k], t.paper)).toBeGreaterThanOrEqual(4.5)
    expect(contrast(t[k], t.frame)).toBeGreaterThanOrEqual(3)
  })

  it.each(['registered', 'franked', 'pending'] as const)('text on a %s fill is >= 4.5:1', (k) => {
    expect(contrast(t.onAccent, t[k])).toBeGreaterThanOrEqual(4.5)
  })

  it('selection tint keeps ink readable', () => {
    expect(contrast(t.ink, mix(t.registered, t.paper, 0.12))).toBeGreaterThanOrEqual(4.5)
  })

  it('every categorical hue is >= 3:1 against paper', () => {
    for (const c of categorical[name]) expect(contrast(c, t.paper), c).toBeGreaterThanOrEqual(3)
  })

  it('categorical hues are distinct', () => {
    expect(new Set(categorical[name]).size).toBe(categorical[name].length)
  })
})

// "No raw hex in components" (12 §10): colours come from tokens, never from literals.
describe('no raw colour literals outside src/theme', () => {
  const root = join(__dirname, '..')
  const files: string[] = []
  const walk = (dir: string) => {
    for (const e of readdirSync(dir)) {
      const p = join(dir, e)
      if (statSync(p).isDirectory()) walk(p)
      else if (/\.(vue|ts|css)$/.test(e) && !/\.test\.ts$/.test(e)) files.push(p)
    }
  }
  walk(root)

  it('finds source files to check', () => expect(files.length).toBeGreaterThan(3))

  it('has none', () => {
    const offenders = files
      .filter((f) => !relative(root, f).startsWith('theme'))
      .filter((f) => /#[0-9a-fA-F]{3,8}\b|rgba?\(|hsla?\(/.test(readFileSync(f, 'utf8')))
      .map((f) => relative(root, f))
    expect(offenders).toEqual([])
  })
})
