import { describe, expect, it } from 'vitest'
import { nearestSpan, nearestWithMail } from './scrub'

const spans = [
  { left: 0, right: 10 },
  { left: 12, right: 22 },
  { left: 24, right: 34 },
]

describe('the bar under the pointer', () => {
  it('is the bar the pointer is over', () => {
    expect(nearestSpan(spans, 5)).toBe(0)
    expect(nearestSpan(spans, 30)).toBe(2)
  })

  it('is the nearer bar when the pointer is in a gap', () => {
    expect(nearestSpan(spans, 10.5)).toBe(0)
    expect(nearestSpan(spans, 11.5)).toBe(1)
  })

  it('is the first or last bar when the drag goes past either end', () => {
    expect(nearestSpan(spans, -200)).toBe(0)
    expect(nearestSpan(spans, 900)).toBe(2)
  })

  it('has no answer when there are no bars', () => {
    expect(nearestSpan([], 5)).toBe(-1)
  })
})

describe('landing only where there is mail', () => {
  it('skips the months with none', () => {
    expect(nearestWithMail(spans, [true, false, true], 14)).toBe(0) // over the empty middle bar: the nearer with mail
    expect(nearestWithMail(spans, [false, false, true], 2)).toBe(2)
  })

  it('has no answer when no month has mail', () => {
    expect(nearestWithMail(spans, [false, false, false], 5)).toBe(-1)
  })
})
