import { describe, expect, it } from 'vitest'
import {
  buildCssBackground,
  buildImgTag,
  detectMimeFromRawBase64,
  estimateBase64Bytes,
  formatByteSize,
  parseImageBase64Input,
  stripDataUrlPrefix
} from './imageBase64'

const SAMPLE_PNG_B64 =
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8/5+hHgAHggJ/PchI7wAAAABJRU5ErkJggg=='

describe('imageBase64 utilities', () => {
  it('parses full data URLs, CSS url(), and img tags', () => {
    const dataUrl = `data:image/png;base64,${SAMPLE_PNG_B64}`
    const p1 = parseImageBase64Input(dataUrl)
    expect(p1.ok).toBe(true)
    expect(p1.mime).toBe('image/png')
    expect(p1.ext).toBe('png')
    expect(p1.rawBase64).toBe(SAMPLE_PNG_B64)
    expect(p1.estimatedBytes).toBeGreaterThan(50)

    const p2 = parseImageBase64Input(`background-image: url("${dataUrl}");`)
    expect(p2.ok).toBe(true)
    expect(p2.dataUrl).toBe(dataUrl)

    const p3 = parseImageBase64Input(`<img src="${dataUrl}" alt="demo" />`)
    expect(p3.ok).toBe(true)
    expect(p3.dataUrl).toBe(dataUrl)
  })

  it('auto-detects MIME from raw base64 payloads', () => {
    expect(detectMimeFromRawBase64(SAMPLE_PNG_B64)).toBe('image/png')
    expect(detectMimeFromRawBase64('/9j/4AAQSkZJRgABAQAAAQABAAD/')).toBe('image/jpeg')
    expect(detectMimeFromRawBase64('PHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciPjwvc3ZnPg==')).toBe(
      'image/svg+xml'
    )

    const parsed = parseImageBase64Input(SAMPLE_PNG_B64)
    expect(parsed.ok).toBe(true)
    expect(parsed.dataUrl).toBe(`data:image/png;base64,${SAMPLE_PNG_B64}`)
  })

  it('rejects invalid input and formats helper snippets cleanly', () => {
    const bad = parseImageBase64Input('not-a-valid-image!!!')
    expect(bad.ok).toBe(false)
    expect(bad.error).toBeTruthy()

    const dataUrl = `data:image/png;base64,${SAMPLE_PNG_B64}`
    expect(stripDataUrlPrefix(dataUrl)).toBe(SAMPLE_PNG_B64)
    expect(buildImgTag(dataUrl, 'logo "1"')).toContain('&quot;1&quot;')
    expect(buildCssBackground(dataUrl)).toBe(`background-image: url("${dataUrl}");`)
    expect(estimateBase64Bytes('AAAA')).toBe(3)
    expect(formatByteSize(1536)).toBe('1.50 KB')
  })
})
