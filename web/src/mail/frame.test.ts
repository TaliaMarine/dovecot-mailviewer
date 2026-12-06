import { describe, expect, it } from 'vitest'
import { FRAME_CSP, FRAME_SANDBOX, IMAGE_PROXY_PATH, frameCsp, cleanForFrame, frameDocument, hostOf } from './frame'

describe('the message frame', () => {
  it('lets images come from the image proxy only, and only when asked to', () => {
    const csp = frameCsp('https://mail.example.test')
    expect(csp).toContain(`img-src data: https://mail.example.test${IMAGE_PROXY_PATH};`)
    expect(csp).toContain("script-src 'none'")
    expect(csp).toContain("default-src 'none'")
    expect(csp.split('; ').find((d) => d.startsWith('img-src'))).toBe(`img-src data: https://mail.example.test${IMAGE_PROXY_PATH}`) // nothing else
    expect(csp).not.toMatch(/\*|unsafe-eval/)
    expect(frameCsp()).toBe(FRAME_CSP)
    expect(frameDocument('<p>x</p>', { imageProxyOrigin: 'http://localhost:8080' })).toContain('img-src data: http://localhost:8080/api/v1/proxy/image;')
    expect(frameDocument('<p>x</p>')).toContain('img-src data:;')
  })

  it('refuses an origin that could add sources or directives to the policy', () => {
    for (const evil of ['https://a.test; script-src *', "https://a.test 'unsafe-inline'", 'https://a.test, https://b.test', '*', 'https://*.test', 'data:', '', 'javascript:alert(1)', 'https://a.test/path']) {
      expect(frameCsp(evil)).toBe(FRAME_CSP)
    }
  })

  it('never allows scripts, in the sandbox or in the document', () => {
    expect(FRAME_SANDBOX).not.toContain('allow-scripts')
    expect(FRAME_SANDBOX.split(' ')).toEqual(['allow-same-origin', 'allow-popups', 'allow-popups-to-escape-sandbox'])
    expect(FRAME_CSP).toContain("script-src 'none'")
    expect(FRAME_CSP).toContain("default-src 'none'")
    expect(FRAME_CSP).not.toMatch(/https?:|\*|unsafe-eval/) // nothing may be loaded from anywhere
    const doc = frameDocument('<p>hi</p>')
    expect(doc).toContain(`content="${FRAME_CSP}"`)
    expect(doc).toContain('<base target="_blank">')
  })

  it('wraps a body without letting it escape the document', () => {
    const doc = frameDocument(cleanForFrame('<p>fine</p><script>alert(1)</script>'))
    expect(doc).toContain('<p>fine</p>')
    expect(doc).not.toContain('<script')
  })

  it('removes what the browser pass is there to catch', () => {
    for (const evil of [
      '<img src=x onerror=alert(1)>', '<a href="javascript:alert(1)">x</a>', '<iframe src="https://evil.example"></iframe>',
      '<form action="https://evil.example"><input name=p></form>', '<svg onload=alert(1)></svg>', '<meta http-equiv=refresh content="0;url=https://evil.example">',
      '<base href="https://evil.example/">', '<object data="https://evil.example"></object>', '<img src="https://evil.example/x.png" srcset="https://evil.example/y.png 2x">',
      '<td background="https://evil.example/b.png">x</td>',
    ]) {
      const out = cleanForFrame(evil).toLowerCase()
      for (const bad of ['onerror', 'onload', 'javascript:', '<iframe', '<form', '<input', '<meta', '<base', '<object', 'srcset', 'background=', 'evil.example/b.png']) {
        expect(out, `${evil} -> ${out}`).not.toContain(bad)
      }
    }
  })

  it('keeps what the server marked as a blocked image, so the reader can say so', () => {
    const out = cleanForFrame('<img alt="logo" data-frk-blocked="remote">')
    expect(out).toContain('data-frk-blocked="remote"')
    expect(out).not.toContain(' src=')
  })

  it('splits a link into the host to emphasise and the rest', () => {
    expect(hostOf('https://acme.example/a/b?c=1')).toEqual({ host: 'acme.example', rest: '/a/b?c=1' })
    expect(hostOf('mailto:a@b.example').host).toBe('mailto:')
    expect(hostOf('not a url')).toEqual({ host: 'not a url', rest: '' })
  })
})
