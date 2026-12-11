export interface ParsedImageBase64 {
  ok: boolean
  dataUrl: string
  rawBase64: string
  mime: string
  ext: string
  estimatedBytes: number
  error?: string
}

const MIME_TO_EXT: Record<string, string> = {
  'image/png': 'png',
  'image/jpeg': 'jpg',
  'image/jpg': 'jpg',
  'image/webp': 'webp',
  'image/gif': 'gif',
  'image/svg+xml': 'svg',
  'image/x-icon': 'ico',
  'image/vnd.microsoft.icon': 'ico',
  'image/bmp': 'bmp',
  'image/avif': 'avif'
}

export function mimeToExtension(mime: string): string {
  return MIME_TO_EXT[mime.toLowerCase()] || 'png'
}

export function formatByteSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '0 B'
  if (bytes < 1024) return `${Math.round(bytes)} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(2)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

export function estimateBase64Bytes(rawBase64: string): number {
  const clean = rawBase64.replace(/\s+/g, '')
  if (!clean) return 0
  let padding = 0
  if (clean.endsWith('==')) padding = 2
  else if (clean.endsWith('=')) padding = 1
  return Math.max(0, Math.floor((clean.length * 3) / 4) - padding)
}

export function detectMimeFromRawBase64(rawBase64: string): string {
  const clean = rawBase64.replace(/\s+/g, '')
  if (clean.startsWith('iVBORw0KGgo')) return 'image/png'
  if (clean.startsWith('/9j/')) return 'image/jpeg'
  if (clean.startsWith('R0lGOD')) return 'image/gif'
  if (clean.startsWith('UklGR')) return 'image/webp'
  if (clean.startsWith('Qk')) return 'image/bmp'
  if (clean.startsWith('AAABAAE')) return 'image/x-icon'
  if (clean.startsWith('PHN2Zy') || clean.startsWith('PD94bW')) return 'image/svg+xml'
  return 'image/png'
}

export function stripDataUrlPrefix(input: string): string {
  const trimmed = input.trim()
  const idx = trimmed.indexOf('base64,')
  if (idx >= 0) {
    return trimmed.slice(idx + 'base64,'.length).replace(/\s+/g, '')
  }
  return trimmed.replace(/\s+/g, '')
}

/**
 * Parses a pasted image Data URL, CSS url(...), <img src="..."> snippet, or raw Base64 payload
 * into a normalized Data URL suitable for previewing and downloading.
 */
export function parseImageBase64Input(raw: string): ParsedImageBase64 {
  let s = raw.trim()
  if (!s) {
    return { ok: false, dataUrl: '', rawBase64: '', mime: '', ext: '', estimatedBytes: 0, error: '' }
  }

  // Extract from <img src="..."> or CSS url("...")
  const srcMatch = s.match(/src\s*=\s*["']([^"']+)["']/i)
  if (srcMatch?.[1]) {
    s = srcMatch[1].trim()
  } else {
    const urlMatch = s.match(/url\(\s*["']?([^"')]+)["']?\s*\)/i)
    if (urlMatch?.[1]) {
      s = urlMatch[1].trim()
    }
  }

  // Full data:image/... URL
  const dataUrlMatch = s.match(/^data:(image\/[a-zA-Z0-9.+-]+)(?:;charset=[^;,]+)?(;base64)?,([\s\S]+)$/i)
  if (dataUrlMatch) {
    const mime = dataUrlMatch[1].toLowerCase()
    const isB64 = Boolean(dataUrlMatch[2])
    const payload = dataUrlMatch[3].trim()
    if (!payload) {
      return {
        ok: false,
        dataUrl: '',
        rawBase64: '',
        mime,
        ext: mimeToExtension(mime),
        estimatedBytes: 0,
        error: 'Data URL 内容为空'
      }
    }
    if (isB64) {
      const cleanB64 = payload.replace(/\s+/g, '')
      return {
        ok: true,
        dataUrl: `data:${mime};base64,${cleanB64}`,
        rawBase64: cleanB64,
        mime,
        ext: mimeToExtension(mime),
        estimatedBytes: estimateBase64Bytes(cleanB64)
      }
    }
    return {
      ok: true,
      dataUrl: `data:${mime},${payload}`,
      rawBase64: '',
      mime,
      ext: mimeToExtension(mime),
      estimatedBytes: payload.length
    }
  }

  // Raw base64 string (strip whitespace)
  const clean = s.replace(/\s+/g, '')
  if (clean.length >= 16 && /^[A-Za-z0-9+/]+={0,2}$/.test(clean)) {
    const mime = detectMimeFromRawBase64(clean)
    return {
      ok: true,
      dataUrl: `data:${mime};base64,${clean}`,
      rawBase64: clean,
      mime,
      ext: mimeToExtension(mime),
      estimatedBytes: estimateBase64Bytes(clean)
    }
  }

  return {
    ok: false,
    dataUrl: '',
    rawBase64: '',
    mime: '',
    ext: '',
    estimatedBytes: 0,
    error: '未识别为有效的图片 Base64 或 Data URL（需以 data:image/... 开头或合法 Base64 编码）'
  }
}

export function buildImgTag(dataUrl: string, alt = 'image'): string {
  const safeAlt = alt.replace(/"/g, '&quot;')
  return `<img src="${dataUrl}" alt="${safeAlt}" />`
}

export function buildCssBackground(dataUrl: string): string {
  return `background-image: url("${dataUrl}");`
}
