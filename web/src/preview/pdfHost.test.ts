import { describe, expect, it } from 'vitest'
import { HOST_ERROR_WORDS, PROTOCOL, command, fromFrame, parseHostEvent, stepZoom } from './pdfHost'

const msg = (o: object) => ({ frk: PROTOCOL, ...o })

describe('what the app accepts from the PDF host', () => {
  it('accepts exactly the messages of the protocol', () => {
    expect(parseHostEvent(msg({ type: 'ready' }))).toEqual({ type: 'ready' })
    expect(parseHostEvent(msg({ type: 'loaded', pages: 7, worker: 'worker' }))).toEqual({ type: 'loaded', pages: 7, worker: 'worker' })
    expect(parseHostEvent(msg({ type: 'loaded', pages: 7, worker: 'main-thread' }))).toMatchObject({ pages: 7 })
    expect(parseHostEvent(msg({ type: 'page', n: 2 }))).toEqual({ type: 'page', n: 2 })
    expect(parseHostEvent(msg({ type: 'zoom', zoom: 1.5 }))).toEqual({ type: 'zoom', zoom: 1.5 })
    expect(parseHostEvent(msg({ type: 'error', reason: 'password' }))).toEqual({ type: 'error', reason: 'password' })
    expect(parseHostEvent(msg({ type: 'error', reason: 'too-many-pages', pages: 9000 }))).toEqual({ type: 'error', reason: 'too-many-pages', pages: 9000 })
    expect(parseHostEvent(msg({ type: 'found', count: 3, at: 1 }))).toEqual({ type: 'found', count: 3, at: 1 })
    expect(parseHostEvent(msg({ type: 'key', name: 'zoomIn' }))).toEqual({ type: 'key', name: 'zoomIn' })
  })

  it('drops everything else, shape by shape', () => {
    const bad: unknown[] = [
      null, undefined, 'ready', 42, [], {}, { type: 'ready' }, // no tag
      { frk: 'other/1', type: 'ready' },
      msg({ type: 'nope' }),
      msg({ type: 'loaded', pages: 0, worker: 'worker' }),
      msg({ type: 'loaded', pages: 2001, worker: 'worker' }),
      msg({ type: 'loaded', pages: 1.5, worker: 'worker' }),
      msg({ type: 'loaded', pages: '3', worker: 'worker' }),
      msg({ type: 'loaded', pages: 3, worker: 'evil' }),
      msg({ type: 'page', n: 0 }),
      msg({ type: 'page', n: -1 }),
      msg({ type: 'page', n: NaN }),
      msg({ type: 'zoom', zoom: Infinity }),
      msg({ type: 'zoom', zoom: 1000 }),
      msg({ type: 'error', reason: 'Error: <img src=x onerror=alert(1)>' }), // the host's words never reach the screen
      msg({ type: 'error' }),
      msg({ type: 'found', count: 2, at: 3 }),
      msg({ type: 'found', count: 5000, at: 0 }),
      msg({ type: 'key', name: 'deleteEverything' }),
    ]
    for (const b of bad) expect(parseHostEvent(b), JSON.stringify(b)).toBeNull()
  })

  it('returns only known fields, so nothing extra rides along', () => {
    const e = parseHostEvent(msg({ type: 'page', n: 3, html: '<b>x</b>', __proto__: { polluted: 1 } }))
    expect(e).toEqual({ type: 'page', n: 3 })
  })

  it('has a fixed wording for every reason', () => {
    for (const reason of ['password', 'invalid', 'empty', 'aborted', 'failed', 'too-many-pages'] as const) expect(HOST_ERROR_WORDS[reason]).toBeTruthy()
  })
})

describe('where a message may come from', () => {
  const frameWindow = {} as Window
  const other = {} as Window
  const good = msg({ type: 'ready' })

  it('accepts the host frame, from its opaque origin', () => {
    expect(fromFrame({ source: frameWindow, origin: 'null', data: good }, frameWindow)).toEqual({ type: 'ready' })
  })

  it('ignores a forged message from any other window, including the app itself and a pop-up', () => {
    expect(fromFrame({ source: other, origin: 'null', data: good }, frameWindow)).toBeNull()
    expect(fromFrame({ source: null, origin: 'null', data: good }, frameWindow)).toBeNull()
    expect(fromFrame({ source: window, origin: window.location.origin, data: good }, frameWindow)).toBeNull()
  })

  it('ignores a message from the right window that claims an origin (the host has none), and when there is no frame', () => {
    expect(fromFrame({ source: frameWindow, origin: 'https://evil.test', data: good }, frameWindow)).toBeNull()
    expect(fromFrame({ source: frameWindow, origin: window.location.origin, data: good }, frameWindow)).toBeNull()
    expect(fromFrame({ source: frameWindow, origin: 'null', data: good }, null)).toBeNull()
    expect(fromFrame({ source: frameWindow, origin: 'null', data: good }, undefined)).toBeNull()
  })

  it('still checks the shape of what the right window sends', () => {
    expect(fromFrame({ source: frameWindow, origin: 'null', data: msg({ type: 'page', n: 'x' }) }, frameWindow)).toBeNull()
  })
})

describe('what the app asks of the host', () => {
  it('tags every command and carries bytes as a transferable buffer', () => {
    const buf = new ArrayBuffer(4)
    expect(command.load(buf)).toEqual({ frk: PROTOCOL, type: 'load', bytes: buf })
    expect(command.goto(3)).toEqual({ frk: PROTOCOL, type: 'goto', page: 3 })
    expect(command.fit()).toEqual({ frk: PROTOCOL, type: 'zoom', mode: 'fit' })
    expect(command.zoom(1.5)).toEqual({ frk: PROTOCOL, type: 'zoom', mode: 'scale', zoom: 1.5 })
    expect(command.find('x', 'next')).toEqual({ frk: PROTOCOL, type: 'find', query: 'x', dir: 'next' })
  })

  it('steps the zoom through fixed levels', () => {
    expect(stepZoom(1, 1)).toBe(1.25)
    expect(stepZoom(1, -1)).toBe(0.75)
    expect(stepZoom(1.1, 1)).toBe(1.25)
    expect(stepZoom(5, 1)).toBe(5)
    expect(stepZoom(0.25, -1)).toBe(0.25)
    expect(stepZoom(0.93, -1)).toBe(0.75)
  })
})
