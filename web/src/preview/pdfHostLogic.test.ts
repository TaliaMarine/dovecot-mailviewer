import { describe, expect, it } from 'vitest'
import {
  CSS_UNITS, MAX_CANVAS_PIXELS, MAX_LIVE_PAGES, MAX_PAGES, PROTOCOL, canvasPlan, clampZoom, findHits, fitWidthZoom, isColour, livePages, parseCommand, reasonOf,
} from '../../pdf-host/logic.mjs'

// The host page itself only runs in a browser (web/e2e/stack/preview.spec.ts); what it decides is tested here.
const cmd = (o: object) => parseCommand({ frk: PROTOCOL, ...o })

describe('what the host accepts from the app', () => {
  it('takes the commands of the protocol and only their known fields', () => {
    const bytes = new ArrayBuffer(8)
    expect(cmd({ type: 'load', bytes, extra: 1 })).toEqual({ type: 'load', bytes })
    expect(cmd({ type: 'goto', page: 3 })).toEqual({ type: 'goto', page: 3 })
    expect(cmd({ type: 'zoom', mode: 'fit' })).toEqual({ type: 'zoom', mode: 'fit' })
    expect(cmd({ type: 'zoom', mode: 'scale', zoom: 2 })).toEqual({ type: 'zoom', mode: 'scale', zoom: 2 })
    expect(cmd({ type: 'zoom', mode: 'scale', zoom: 500 })).toEqual({ type: 'zoom', mode: 'scale', zoom: 5 }) // clamped
    expect(cmd({ type: 'find', query: 'word', dir: 'next' })).toEqual({ type: 'find', query: 'word', dir: 'next' })
    expect(cmd({ type: 'theme', paper: 'rgb(1, 2, 3)', ink: 'rgb(4, 5, 6)', frame: 'rgb(7, 8, 9)' })).toMatchObject({ type: 'theme' })
  })

  it('drops anything else', () => {
    for (const bad of [
      null, 'load', {}, { type: 'load' }, { frk: 'x', type: 'load', bytes: new ArrayBuffer(1) },
      { frk: PROTOCOL, type: 'load', bytes: [1, 2, 3] },
      { frk: PROTOCOL, type: 'load', bytes: new Uint8Array(4) }, // a view is not the buffer: the app sends the buffer
      { frk: PROTOCOL, type: 'load', bytes: 'string' },
      { frk: PROTOCOL, type: 'goto', page: 0 }, { frk: PROTOCOL, type: 'goto', page: 1.5 }, { frk: PROTOCOL, type: 'goto', page: MAX_PAGES + 1 }, { frk: PROTOCOL, type: 'goto', page: '2' },
      { frk: PROTOCOL, type: 'zoom', mode: 'scale', zoom: NaN }, { frk: PROTOCOL, type: 'zoom', mode: 'other' },
      { frk: PROTOCOL, type: 'find', query: 'x'.repeat(201), dir: 'next' }, { frk: PROTOCOL, type: 'find', query: 'x', dir: 'sideways' }, { frk: PROTOCOL, type: 'find', query: 5, dir: 'next' },
      { frk: PROTOCOL, type: 'theme', paper: 'red; background:url(http://evil)', ink: 'black', frame: 'white' },
      { frk: PROTOCOL, type: 'whatever' },
    ]) {
      expect(parseCommand(bad), JSON.stringify(bad)).toBeNull()
    }
  })

  it('takes colours only as plain colour values', () => {
    for (const ok of ['rgb(1, 2, 3)', 'rgba(0, 0, 0, 0.5)', 'color(srgb 0.1 0.2 0.3)', 'rgb(1 2 3 / 50%)', 'hsl(10 20% 30%)']) expect(isColour(ok), ok).toBe(true)
    for (const bad of ['', 'url(http://evil)', 'var(--x)', 'red; x:y', '{}', 'expression(1)', 'x'.repeat(81), 5, null, 'image(a)']) expect(isColour(bad), String(bad)).toBe(false)
  })
})

describe('limits and scales', () => {
  it('clamps the zoom and fits a page to a width', () => {
    expect(clampZoom(0.01)).toBe(0.25)
    expect(clampZoom(99)).toBe(5)
    expect(clampZoom(NaN)).toBe(1)
    // A 612 pt page in a 1000 px pane with a 12 px gutter either side.
    expect(fitWidthZoom(1000, 612)).toBeCloseTo((1000 - 24) / (612 * CSS_UNITS), 5)
    expect(fitWidthZoom(0, 612)).toBe(0.25)
  })

  it('draws as sharp as the screen allows, and no sharper than the canvas budget', () => {
    expect(canvasPlan(800, 1000, 2)).toMatchObject({ tooBig: false, scale: 2 })
    expect(canvasPlan(800, 1000, 0.5).scale).toBe(1) // never below one pixel per pixel
    const big = canvasPlan(3000, 4000, 3) // 12 MP at 1x already
    expect(big.tooBig).toBe(false)
    expect(big.capped).toBe(true)
    expect(3000 * 4000 * big.scale ** 2).toBeLessThanOrEqual(MAX_CANVAS_PIXELS * 1.0001)
  })

  it('refuses a page that would not fit even blurry, and nonsense sizes', () => {
    expect(canvasPlan(40000, 40000, 1).tooBig).toBe(true) // a 14,400 pt page at 500% in the extreme
    expect(canvasPlan(0, 10, 1).tooBig).toBe(true)
    expect(canvasPlan(NaN, 10, 1).tooBig).toBe(true)
    expect(canvasPlan(Infinity, 10, 1).tooBig).toBe(true)
  })

  it('keeps few pages drawn, the visible ones first', () => {
    expect(livePages([], 10)).toEqual([])
    expect(livePages([3], 10)).toEqual([3, 4, 2])
    expect(livePages([10], 10)).toEqual([10, 9])
    expect(livePages([1, 2], 10)).toEqual([1, 2, 3])
    const many = livePages(Array.from({ length: 50 }, (_, i) => i + 1), 2000)
    expect(many).toHaveLength(MAX_LIVE_PAGES)
    expect(many[0]).toBe(1)
    expect(livePages([0, 99], 10)).toEqual([]) // out of range
  })
})

describe('finding words', () => {
  it('finds every occurrence, case-insensitively, in page order, up to a cap', () => {
    expect(findHits(['Hello hello', 'nothing', 'HELLO'], ' Hello ')).toEqual([{ page: 1, nth: 0 }, { page: 1, nth: 1 }, { page: 3, nth: 0 }])
    expect(findHits(['a'], '')).toEqual([])
    expect(findHits(['aaaa'], 'a', 2)).toHaveLength(2)
  })
})

describe('naming a failure', () => {
  it('maps pdf.js errors to a few fixed reasons and nothing of the file', () => {
    expect(reasonOf({ name: 'PasswordException', message: 'secret' })).toBe('password')
    expect(reasonOf({ name: 'InvalidPDFException' })).toBe('invalid')
    expect(reasonOf({ name: 'MissingPDFException' })).toBe('empty')
    expect(reasonOf({ name: 'AbortException' })).toBe('aborted')
    expect(reasonOf(new Error('<script>'))).toBe('failed')
    expect(reasonOf(null)).toBe('failed')
  })
})
