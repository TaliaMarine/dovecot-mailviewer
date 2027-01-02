import { describe, expect, it } from 'vitest'
import { CAPS, MB, cardText, chooseKind, extensionOf } from './kinds'

const choose = (filename: string, mime: string, size = 1000) => chooseKind({ filename, mime, size })

describe('choosing how to show a file', () => {
  it('shows pictures of the kinds that cannot run, by type and name', () => {
    for (const [name, mime] of [['a.png', 'image/png'], ['a.JPG', 'image/jpeg'], ['a.jpeg', 'image/jpeg; name=a.jpeg'], ['a.gif', 'image/gif'], ['a.webp', 'image/webp'], ['a.bmp', 'image/bmp']] as const) {
      expect(choose(name, mime).kind, name).toBe('image')
    }
  })

  it('never draws an SVG, whatever it says it is', () => {
    expect(choose('logo.svg', 'image/svg+xml')).toMatchObject({ kind: 'card', reason: 'svg' })
    expect(choose('logo.svg', 'image/png')).toMatchObject({ kind: 'card', reason: 'svg' })
    expect(choose('logo.png', 'image/svg+xml')).toMatchObject({ kind: 'card', reason: 'svg' })
    expect(choose('logo.svg', 'application/octet-stream')).toMatchObject({ kind: 'card', reason: 'svg' })
  })

  it('does not show web pages or programs', () => {
    expect(choose('page.html', 'text/html')).toMatchObject({ kind: 'card', reason: 'html' })
    expect(choose('page.txt', 'text/html')).toMatchObject({ kind: 'card', reason: 'html' })
    expect(choose('setup.exe', 'application/octet-stream')).toMatchObject({ kind: 'card', reason: 'risky' })
    expect(choose('setup.exe', 'image/png')).toMatchObject({ kind: 'card', reason: 'risky' })
    expect(choose('photo.png', 'application/x-msdownload')).toMatchObject({ kind: 'card', reason: 'risky' })
    expect(choose('invoice.docm', 'application/vnd.ms-word.document.macroEnabled.12')).toMatchObject({ kind: 'card', reason: 'risky' })
  })

  it('shows a PDF only when name and type agree or one says nothing', () => {
    expect(choose('a.pdf', 'application/pdf').kind).toBe('pdf')
    expect(choose('a.pdf', 'application/octet-stream').kind).toBe('pdf')
    expect(choose('noextension', 'application/pdf').kind).toBe('pdf')
    expect(choose('a.pdf', '').kind).toBe('pdf')
    expect(choose('a.pdf', 'image/png')).toMatchObject({ kind: 'card', reason: 'mismatch' })
    expect(choose('a.png', 'application/pdf')).toMatchObject({ kind: 'card', reason: 'mismatch' })
    expect(choose('a.docx', 'application/pdf')).toMatchObject({ kind: 'card', reason: 'mismatch' })
  })

  it('shows text, and tables with the right separator', () => {
    expect(choose('notes.txt', 'text/plain').kind).toBe('text')
    expect(choose('main.go', 'application/octet-stream').kind).toBe('text')
    expect(choose('data.json', 'application/json').kind).toBe('text')
    expect(choose('a.xml', 'text/xml').kind).toBe('text')
    expect(choose('README.md', 'text/markdown').kind).toBe('text')
    expect(choose('x.log', 'text/plain').kind).toBe('text')
    expect(choose('t.csv', 'text/csv')).toMatchObject({ kind: 'table', delimiter: ',' })
    expect(choose('t.csv', 'text/plain')).toMatchObject({ kind: 'table', delimiter: ',' })
    expect(choose('t.tsv', 'text/tab-separated-values')).toMatchObject({ kind: 'table', delimiter: '\t' })
    expect(choose('t.tsv', 'text/plain')).toMatchObject({ kind: 'table', delimiter: '\t' })
  })

  it('makes Office files, archives and unknown files a card, with their reason', () => {
    expect(choose('a.docx', 'application/vnd.openxmlformats-officedocument.wordprocessingml.document')).toMatchObject({ kind: 'card', reason: 'office', label: 'Word document' })
    expect(choose('a.xlsx', 'application/octet-stream')).toMatchObject({ kind: 'card', reason: 'office' })
    expect(choose('a.zip', 'application/zip')).toMatchObject({ kind: 'card', reason: 'archive' })
    expect(choose('a.docx', 'application/zip').kind).toBe('card') // a common mislabel: still a card, not an error
    expect(choose('a.mp4', 'video/mp4')).toMatchObject({ kind: 'card', reason: 'media' })
    expect(choose('a.zzz', 'application/x-thing')).toMatchObject({ kind: 'card', reason: 'other' })
  })

  it('applies the size caps, and calls an empty file empty', () => {
    expect(choose('a.png', 'image/png', CAPS.image).kind).toBe('image')
    expect(choose('a.png', 'image/png', CAPS.image + 1)).toMatchObject({ kind: 'card', reason: 'too-big' })
    expect(choose('a.pdf', 'application/pdf', CAPS.pdf).kind).toBe('pdf')
    expect(choose('a.pdf', 'application/pdf', CAPS.pdf + 1)).toMatchObject({ kind: 'card', reason: 'too-big' })
    expect(choose('a.txt', 'text/plain', CAPS.text + 1)).toMatchObject({ kind: 'card', reason: 'too-big' })
    expect(CAPS.image).toBe(15 * MB)
    expect(CAPS.pdf).toBe(30 * MB)
    expect(choose('a.pdf', 'application/pdf', 0)).toMatchObject({ kind: 'card', reason: 'empty' })
  })

  it('reads the extension only when it is a plain one', () => {
    expect(extensionOf('a.tar.GZ')).toBe('gz')
    expect(extensionOf('noext')).toBe('')
    expect(extensionOf('trailing.')).toBe('')
    expect(extensionOf('weird.p n g')).toBe('')
    // A right-to-left override can make "photo.png.exe" look like "photo.exe.png": the real extension is what counts.
    expect(extensionOf('photo.\u202egnp.exe')).toBe('exe')
    expect(choose('photo.\u202egnp.exe', 'image/png')).toMatchObject({ kind: 'card', reason: 'risky' })
  })

  it('says why in words, with the size and the cap for a big file', () => {
    const big = choose('a.pdf', 'application/pdf', CAPS.pdf + 1)
    expect(cardText(big, CAPS.pdf + 1, CAPS.pdf)).toMatch(/too large to show here \(the limit is 30 MB\)/)
    expect(cardText(choose('logo.svg', 'image/svg+xml'), 10)).toMatch(/SVG pictures are not shown here/)
    expect(cardText(choose('a.exe', 'x'), 10)).toMatch(/never shown here/)
  })
})
