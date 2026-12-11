// Pure TypeScript SVG normalization & iconfont compliance engine.
// Converts basic SVG shapes to <path>, resolves <style> classes, flattens <g> + transform matrices,
// removes transparent placeholder rects & unsupported metadata, optionally expands stroke outlines
// into filled paths, and normalizes coordinates to iconfont's standard 1024x1024 viewBox.

export type SvgColorMode = 'strip' | 'currentColor' | 'keep'

export interface SvgNormalizeOptions {
  targetSize?: number
  paddingPercent?: number
  colorMode?: SvgColorMode
  outlineStroke?: boolean
  precision?: number
}

export interface SvgAuditIssue {
  code: string
  severity: 'fixed' | 'warn'
  message: string
}

export interface SvgNormalizeResult {
  ok: boolean
  outputSvg: string
  originalViewBox: string
  normalizedViewBox: string
  pathCount: number
  originalBytes: number
  outputBytes: number
  issues: SvgAuditIssue[]
  error?: string
}

interface XmlNode {
  tag: string
  attrs: Record<string, string>
  children: XmlNode[]
  text: string
}

type Matrix = [number, number, number, number, number, number]

interface Point {
  x: number
  y: number
}

type AbsSeg =
  | { cmd: 'M'; x: number; y: number }
  | { cmd: 'L'; x: number; y: number }
  | { cmd: 'C'; x1: number; y1: number; x2: number; y2: number; x: number; y: number }
  | { cmd: 'Q'; x1: number; y1: number; x: number; y: number }
  | { cmd: 'Z' }

interface InheritedStyle {
  fill: string
  fillRule: string
  fillOpacity: number
  stroke: string
  strokeWidth: number
  strokeLinecap: string
  strokeLinejoin: string
  strokeMiterlimit: number
  strokeOpacity: number
  opacity: number
  display: string
  visibility: string
}

const IDENTITY: Matrix = [1, 0, 0, 1, 0, 0]

function mulMatrix(m1: Matrix, m2: Matrix): Matrix {
  return [
    m1[0] * m2[0] + m1[2] * m2[1],
    m1[1] * m2[0] + m1[3] * m2[1],
    m1[0] * m2[2] + m1[2] * m2[3],
    m1[1] * m2[2] + m1[3] * m2[3],
    m1[0] * m2[4] + m1[2] * m2[5] + m1[4],
    m1[1] * m2[4] + m1[3] * m2[5] + m1[5]
  ]
}

function applyMat(m: Matrix, x: number, y: number): Point {
  return {
    x: m[0] * x + m[2] * y + m[4],
    y: m[1] * x + m[3] * y + m[5]
  }
}

function avgScale(m: Matrix): number {
  const sx = Math.hypot(m[0], m[1])
  const sy = Math.hypot(m[2], m[3])
  return (sx + sy) / 2 || 1
}

function parseTransform(raw?: string): Matrix {
  if (!raw || !raw.trim()) return IDENTITY
  let mat: Matrix = [...IDENTITY]
  const re = /([a-zA-Z]+)\s*\(([^)]*)\)/g
  let match: RegExpExecArray | null
  while ((match = re.exec(raw)) !== null) {
    const fn = match[1].toLowerCase()
    const nums = (match[2].match(/[-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?/g) || []).map(Number)
    let cur: Matrix = IDENTITY
    if (fn === 'matrix' && nums.length >= 6) {
      cur = [nums[0], nums[1], nums[2], nums[3], nums[4], nums[5]]
    } else if (fn === 'translate' && nums.length >= 1) {
      cur = [1, 0, 0, 1, nums[0], nums[1] ?? 0]
    } else if (fn === 'scale' && nums.length >= 1) {
      const sx = nums[0]
      const sy = nums.length >= 2 ? nums[1] : sx
      cur = [sx, 0, 0, sy, 0, 0]
    } else if (fn === 'rotate' && nums.length >= 1) {
      const rad = (nums[0] * Math.PI) / 180
      const cos = Math.cos(rad)
      const sin = Math.sin(rad)
      if (nums.length >= 3) {
        const cx = nums[1]
        const cy = nums[2]
        cur = mulMatrix([1, 0, 0, 1, cx, cy], mulMatrix([cos, sin, -sin, cos, 0, 0], [1, 0, 0, 1, -cx, -cy]))
      } else {
        cur = [cos, sin, -sin, cos, 0, 0]
      }
    } else if (fn === 'skewx' && nums.length >= 1) {
      cur = [1, 0, Math.tan((nums[0] * Math.PI) / 180), 1, 0, 0]
    } else if (fn === 'skewy' && nums.length >= 1) {
      cur = [1, Math.tan((nums[0] * Math.PI) / 180), 0, 1, 0, 0]
    }
    mat = mulMatrix(mat, cur)
  }
  return mat
}

// =========================================================================
// Lightweight self-contained XML/SVG parser (works identically in Browser & Node)
// =========================================================================

function decodeEntities(s: string): string {
  return s
    .replace(/&quot;/g, '"')
    .replace(/&apos;/g, "'")
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&amp;/g, '&')
}

function parseAttributes(attrStr: string): Record<string, string> {
  const attrs: Record<string, string> = {}
  const re = /([a-zA-Z_:][\w:.-]*)\s*=\s*(?:"([^"]*)"|'([^']*)')/g
  let m: RegExpExecArray | null
  while ((m = re.exec(attrStr)) !== null) {
    attrs[m[1]] = decodeEntities(m[2] ?? m[3] ?? '')
  }
  return attrs
}

function parseSvgXml(raw: string): XmlNode | null {
  const cleaned = raw
    .replace(/^\uFEFF/, '')
    .replace(/<\?[\s\S]*?\?>/g, '')
    .replace(/<!DOCTYPE[\s\S]*?>/gi, '')
    .replace(/<!--[\s\S]*?-->/g, '')
    .replace(/<!\[CDATA\[([\s\S]*?)\]\]>/g, '$1')

  const root: XmlNode = { tag: '__root__', attrs: {}, children: [], text: '' }
  const stack: XmlNode[] = [root]

  const tagRe = /<\/?([a-zA-Z_:][\w:.-]*)((?:\s+[^<>]*?)?)\s*(\/?)>/g
  let lastIndex = 0
  let match: RegExpExecArray | null

  while ((match = tagRe.exec(cleaned)) !== null) {
    const textChunk = cleaned.slice(lastIndex, match.index)
    if (textChunk && stack.length > 0) {
      stack[stack.length - 1].text += textChunk
    }
    lastIndex = tagRe.lastIndex

    const full = match[0]
    const rawTag = match[1]
    const tag = rawTag.includes(':') ? rawTag.split(':').pop()!.toLowerCase() : rawTag.toLowerCase()
    const attrPart = match[2] || ''
    const selfClosing = match[3] === '/'

    if (full.startsWith('</')) {
      for (let i = stack.length - 1; i >= 1; i--) {
        if (stack[i].tag === tag) {
          stack.length = i
          break
        }
      }
    } else {
      const node: XmlNode = {
        tag,
        attrs: parseAttributes(attrPart),
        children: [],
        text: ''
      }
      stack[stack.length - 1].children.push(node)
      if (!selfClosing) {
        stack.push(node)
      }
    }
  }

  return root.children.find((c) => c.tag === 'svg') || null
}

function parseCssDeclarations(declText: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const part of declText.split(';')) {
    const colon = part.indexOf(':')
    if (colon <= 0) continue
    const k = part.slice(0, colon).trim().toLowerCase()
    const v = part.slice(colon + 1).replace(/!important/gi, '').trim()
    if (k && v) out[k] = v
  }
  return out
}

function extractStyleRules(node: XmlNode, rules: Map<string, Record<string, string>>) {
  if (node.tag === 'style' && node.text) {
    const re = /([^{]+)\{([^}]*)\}/g
    let m: RegExpExecArray | null
    while ((m = re.exec(node.text)) !== null) {
      const decls = parseCssDeclarations(m[2])
      for (const sel of m[1].split(',')) {
        const s = sel.trim()
        if (s.startsWith('.') || s.startsWith('#') || /^[a-zA-Z]+$/.test(s)) {
          rules.set(s, { ...(rules.get(s) || {}), ...decls })
        }
      }
    }
  }
  for (const child of node.children) {
    extractStyleRules(child, rules)
  }
}

function indexNodesById(node: XmlNode, map: Map<string, XmlNode>) {
  if (node.attrs.id) {
    map.set(node.attrs.id.trim(), node)
  }
  for (const child of node.children) {
    indexNodesById(child, map)
  }
}

function parseColorWithAlpha(raw: string): { color: string; alpha: number } {
  const s = raw.trim()
  if (!s) return { color: '', alpha: 1 }
  // #RRGGBBAA
  const hex8 = /^#([0-9a-fA-F]{6})([0-9a-fA-F]{2})$/.exec(s)
  if (hex8) {
    return { color: `#${hex8[1]}`, alpha: parseInt(hex8[2], 16) / 255 }
  }
  // #RGBA
  const hex4 = /^#([0-9a-fA-F])([0-9a-fA-F])([0-9a-fA-F])([0-9a-fA-F])$/.exec(s)
  if (hex4) {
    return {
      color: `#${hex4[1]}${hex4[1]}${hex4[2]}${hex4[2]}${hex4[3]}${hex4[3]}`,
      alpha: parseInt(`${hex4[4]}${hex4[4]}`, 16) / 255
    }
  }
  // rgba(r, g, b, a) or rgb(r g b / a)
  const rgba = /^rgba?\(\s*([\d.]+%?)\s*[,\s]\s*([\d.]+%?)\s*[,\s]\s*([\d.]+%?)(?:\s*[,/]\s*([\d.]+%?))?\s*\)$/i.exec(s)
  if (rgba) {
    const ch = (v: string) => {
      const n = v.endsWith('%') ? (parseFloat(v) / 100) * 255 : parseFloat(v)
      return Math.max(0, Math.min(255, Math.round(n)))
    }
    const hex = (n: number) => n.toString(16).padStart(2, '0')
    let alpha = 1
    if (rgba[4] !== undefined) {
      alpha = rgba[4].endsWith('%') ? parseFloat(rgba[4]) / 100 : parseFloat(rgba[4])
      if (!Number.isFinite(alpha)) alpha = 1
    }
    return {
      color: `#${hex(ch(rgba[1]))}${hex(ch(rgba[2]))}${hex(ch(rgba[3]))}`,
      alpha: Math.max(0, Math.min(1, alpha))
    }
  }
  return { color: s, alpha: 1 }
}

function resolveGradientFallback(urlVal: string, idMap: Map<string, XmlNode>): { color: string; alpha: number } {
  const m = /url\(\s*['"]?#([^)'"]+)['"]?\s*\)/i.exec(urlVal)
  if (!m) return { color: '#000000', alpha: 1 }
  const gradNode = idMap.get(m[1])
  if (!gradNode) return { color: '#000000', alpha: 1 }
  const stop = gradNode.children.find((c) => c.tag === 'stop')
  if (!stop) return { color: '#000000', alpha: 1 }
  const styleDecls = stop.attrs.style ? parseCssDeclarations(stop.attrs.style) : {}
  const rawColor = styleDecls['stop-color'] || stop.attrs['stop-color'] || '#000000'
  const rawOp = styleDecls['stop-opacity'] || stop.attrs['stop-opacity']
  const parsed = parseColorWithAlpha(rawColor)
  let op = parsed.alpha
  if (rawOp) {
    const v = rawOp.trim().endsWith('%') ? parseFloat(rawOp) / 100 : parseFloat(rawOp)
    if (Number.isFinite(v)) op *= Math.max(0, Math.min(1, v))
  }
  return { color: parsed.color || '#000000', alpha: op }
}

// =========================================================================
// SVG Path parser + Arc-to-Cubic conversion
// =========================================================================

function arcToCubics(
  x1: number,
  y1: number,
  rxIn: number,
  ryIn: number,
  phiDeg: number,
  largeArcFlag: number,
  sweepFlag: number,
  x2: number,
  y2: number
): AbsSeg[] {
  let rx = Math.abs(rxIn)
  let ry = Math.abs(ryIn)
  if ((x1 === x2 && y1 === y2) || rx === 0 || ry === 0) {
    return [{ cmd: 'L', x: x2, y: y2 }]
  }

  const phi = (phiDeg * Math.PI) / 180
  const cosPhi = Math.cos(phi)
  const sinPhi = Math.sin(phi)

  const dx2 = (x1 - x2) / 2
  const dy2 = (y1 - y2) / 2
  const x1p = cosPhi * dx2 + sinPhi * dy2
  const y1p = -sinPhi * dx2 + cosPhi * dy2

  const rxSq = rx * rx
  const rySq = ry * ry
  const x1pSq = x1p * x1p
  const y1pSq = y1p * y1p

  const lambda = x1pSq / rxSq + y1pSq / rySq
  if (lambda > 1) {
    const scale = Math.sqrt(lambda)
    rx *= scale
    ry *= scale
  }

  const rx2 = rx * rx
  const ry2 = ry * ry
  const num = Math.max(0, rx2 * ry2 - rx2 * y1pSq - ry2 * x1pSq)
  const den = rx2 * y1pSq + ry2 * x1pSq
  const coef = (largeArcFlag === sweepFlag ? -1 : 1) * (den === 0 ? 0 : Math.sqrt(num / den))
  const cxp = coef * ((rx * y1p) / ry)
  const cyp = coef * (-(ry * x1p) / rx)

  const cx = cosPhi * cxp - sinPhi * cyp + (x1 + x2) / 2
  const cy = sinPhi * cxp + cosPhi * cyp + (y1 + y2) / 2

  const vecAngle = (ux: number, uy: number, vx: number, vy: number) => {
    const sign = ux * vy - uy * vx < 0 ? -1 : 1
    const dot = ux * vx + uy * vy
    const len = Math.hypot(ux, uy) * Math.hypot(vx, vy)
    const ratio = len === 0 ? 1 : Math.max(-1, Math.min(1, dot / len))
    return sign * Math.acos(ratio)
  }

  const theta1 = vecAngle(1, 0, (x1p - cxp) / rx, (y1p - cyp) / ry)
  let dTheta = vecAngle((x1p - cxp) / rx, (y1p - cyp) / ry, (-x1p - cxp) / rx, (-y1p - cyp) / ry)
  if (!sweepFlag && dTheta > 0) dTheta -= 2 * Math.PI
  if (sweepFlag && dTheta < 0) dTheta += 2 * Math.PI

  const segCount = Math.max(1, Math.ceil(Math.abs(dTheta) / (Math.PI / 2)))
  const delta = dTheta / segCount
  const t = (4 / 3) * Math.tan(delta / 4)

  const out: AbsSeg[] = []
  let angle = theta1
  for (let i = 0; i < segCount; i++) {
    const nextAngle = angle + delta
    const cosA = Math.cos(angle)
    const sinA = Math.sin(angle)
    const cosB = Math.cos(nextAngle)
    const sinB = Math.sin(nextAngle)

    const p1x = cosA - t * sinA
    const p1y = sinA + t * cosA
    const p2x = cosB + t * sinB
    const p2y = sinB - t * cosB

    const mapPt = (px: number, py: number): Point => ({
      x: cx + cosPhi * rx * px - sinPhi * ry * py,
      y: cy + sinPhi * rx * px + cosPhi * ry * py
    })

    const c1 = mapPt(p1x, p1y)
    const c2 = mapPt(p2x, p2y)
    const end = i === segCount - 1 ? { x: x2, y: y2 } : mapPt(cosB, sinB)
    out.push({ cmd: 'C', x1: c1.x, y1: c1.y, x2: c2.x, y2: c2.y, x: end.x, y: end.y })
    angle = nextAngle
  }
  return out
}

function parsePathData(d: string): AbsSeg[] {
  const segs: AbsSeg[] = []
  const len = d.length
  let pos = 0
  let cmd = ''
  let cx = 0
  let cy = 0
  let sx = 0
  let sy = 0
  let lastCtrlX = 0
  let lastCtrlY = 0
  let prevCmd = ''

  const skipSep = () => {
    while (pos < len && (d[pos] === ' ' || d[pos] === '\t' || d[pos] === '\n' || d[pos] === '\r' || d[pos] === ',')) {
      pos++
    }
  }

  const peekIsCmd = (): boolean => {
    skipSep()
    return pos < len && /[a-zA-Z]/.test(d[pos])
  }

  const peekIsNum = (): boolean => {
    skipSep()
    return pos < len && /[-+.\d]/.test(d[pos])
  }

  const readNum = (): number => {
    skipSep()
    const m = /^[-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?/.exec(d.slice(pos))
    if (!m) return 0
    pos += m[0].length
    return parseFloat(m[0])
  }

  // Per SVG 1.1/2 spec, arc flags are single '0' or '1' digits and may omit trailing whitespace (e.g. `012.5`).
  const readFlag = (): number => {
    skipSep()
    if (pos < len && (d[pos] === '0' || d[pos] === '1')) {
      return d[pos++] === '1' ? 1 : 0
    }
    return readNum() !== 0 ? 1 : 0
  }

  while (pos < len) {
    skipSep()
    if (pos >= len) break
    if (peekIsCmd()) {
      cmd = d[pos++]
    } else if (!cmd) {
      pos++
      continue
    }

    const upper = cmd.toUpperCase()
    const rel = cmd !== upper

    if (upper === 'Z') {
      segs.push({ cmd: 'Z' })
      cx = sx
      cy = sy
      prevCmd = 'Z'
      cmd = ''
      continue
    }

    if (upper === 'M') {
      let first = true
      while (peekIsNum()) {
        const x = readNum() + (rel ? cx : 0)
        const y = readNum() + (rel ? cy : 0)
        if (first) {
          segs.push({ cmd: 'M', x, y })
          sx = x
          sy = y
          first = false
          prevCmd = 'M'
        } else {
          segs.push({ cmd: 'L', x, y })
          prevCmd = 'L'
        }
        cx = x
        cy = y
      }
      continue
    }

    if (upper === 'L') {
      while (peekIsNum()) {
        const x = readNum() + (rel ? cx : 0)
        const y = readNum() + (rel ? cy : 0)
        segs.push({ cmd: 'L', x, y })
        cx = x
        cy = y
        prevCmd = 'L'
      }
      continue
    }

    if (upper === 'H') {
      while (peekIsNum()) {
        const x = readNum() + (rel ? cx : 0)
        segs.push({ cmd: 'L', x, y: cy })
        cx = x
        prevCmd = 'L'
      }
      continue
    }

    if (upper === 'V') {
      while (peekIsNum()) {
        const y = readNum() + (rel ? cy : 0)
        segs.push({ cmd: 'L', x: cx, y })
        cy = y
        prevCmd = 'L'
      }
      continue
    }

    if (upper === 'C') {
      while (peekIsNum()) {
        const x1 = readNum() + (rel ? cx : 0)
        const y1 = readNum() + (rel ? cy : 0)
        const x2 = readNum() + (rel ? cx : 0)
        const y2 = readNum() + (rel ? cy : 0)
        const x = readNum() + (rel ? cx : 0)
        const y = readNum() + (rel ? cy : 0)
        segs.push({ cmd: 'C', x1, y1, x2, y2, x, y })
        lastCtrlX = x2
        lastCtrlY = y2
        cx = x
        cy = y
        prevCmd = 'C'
      }
      continue
    }

    if (upper === 'S') {
      while (peekIsNum()) {
        const x1 = prevCmd === 'C' || prevCmd === 'S' ? 2 * cx - lastCtrlX : cx
        const y1 = prevCmd === 'C' || prevCmd === 'S' ? 2 * cy - lastCtrlY : cy
        const x2 = readNum() + (rel ? cx : 0)
        const y2 = readNum() + (rel ? cy : 0)
        const x = readNum() + (rel ? cx : 0)
        const y = readNum() + (rel ? cy : 0)
        segs.push({ cmd: 'C', x1, y1, x2, y2, x, y })
        lastCtrlX = x2
        lastCtrlY = y2
        cx = x
        cy = y
        prevCmd = 'S'
      }
      continue
    }

    if (upper === 'Q') {
      while (peekIsNum()) {
        const x1 = readNum() + (rel ? cx : 0)
        const y1 = readNum() + (rel ? cy : 0)
        const x = readNum() + (rel ? cx : 0)
        const y = readNum() + (rel ? cy : 0)
        segs.push({ cmd: 'Q', x1, y1, x, y })
        lastCtrlX = x1
        lastCtrlY = y1
        cx = x
        cy = y
        prevCmd = 'Q'
      }
      continue
    }

    if (upper === 'T') {
      while (peekIsNum()) {
        const x1 = prevCmd === 'Q' || prevCmd === 'T' ? 2 * cx - lastCtrlX : cx
        const y1 = prevCmd === 'Q' || prevCmd === 'T' ? 2 * cy - lastCtrlY : cy
        const x = readNum() + (rel ? cx : 0)
        const y = readNum() + (rel ? cy : 0)
        segs.push({ cmd: 'Q', x1, y1, x, y })
        lastCtrlX = x1
        lastCtrlY = y1
        cx = x
        cy = y
        prevCmd = 'T'
      }
      continue
    }

    if (upper === 'A') {
      while (peekIsNum()) {
        const rx = readNum()
        const ry = readNum()
        const rot = readNum()
        const largeArc = readFlag()
        const sweep = readFlag()
        const x = readNum() + (rel ? cx : 0)
        const y = readNum() + (rel ? cy : 0)
        const cubics = arcToCubics(cx, cy, rx, ry, rot, largeArc, sweep, x, y)
        segs.push(...cubics)
        cx = x
        cy = y
        prevCmd = 'A'
      }
      continue
    }

    break
  }

  return segs
}

function transformSegments(segs: AbsSeg[], mat: Matrix): AbsSeg[] {
  return segs.map((s) => {
    if (s.cmd === 'Z') return s
    if (s.cmd === 'M' || s.cmd === 'L') {
      const p = applyMat(mat, s.x, s.y)
      return { cmd: s.cmd, x: p.x, y: p.y }
    }
    if (s.cmd === 'Q') {
      const p1 = applyMat(mat, s.x1, s.y1)
      const p = applyMat(mat, s.x, s.y)
      return { cmd: 'Q', x1: p1.x, y1: p1.y, x: p.x, y: p.y }
    }
    const p1 = applyMat(mat, s.x1, s.y1)
    const p2 = applyMat(mat, s.x2, s.y2)
    const p = applyMat(mat, s.x, s.y)
    return { cmd: 'C', x1: p1.x, y1: p1.y, x2: p2.x, y2: p2.y, x: p.x, y: p.y }
  })
}

function fmtNum(n: number, precision: number): string {
  const fixed = Number(n.toFixed(precision))
  if (Object.is(fixed, -0)) return '0'
  return String(fixed)
}

function serializeSegments(segs: AbsSeg[], precision: number): string {
  const parts: string[] = []
  for (const s of segs) {
    if (s.cmd === 'Z') {
      parts.push('Z')
    } else if (s.cmd === 'M' || s.cmd === 'L') {
      parts.push(`${s.cmd}${fmtNum(s.x, precision)} ${fmtNum(s.y, precision)}`)
    } else if (s.cmd === 'Q') {
      parts.push(
        `Q${fmtNum(s.x1, precision)} ${fmtNum(s.y1, precision)} ${fmtNum(s.x, precision)} ${fmtNum(s.y, precision)}`
      )
    } else {
      parts.push(
        `C${fmtNum(s.x1, precision)} ${fmtNum(s.y1, precision)} ${fmtNum(s.x2, precision)} ${fmtNum(s.y2, precision)} ${fmtNum(s.x, precision)} ${fmtNum(s.y, precision)}`
      )
    }
  }
  return parts.join('')
}

// =========================================================================
// Basic Shape -> Path Segments
// =========================================================================

function numAttr(attrs: Record<string, string>, name: string, fallback = 0): number {
  const raw = attrs[name]
  if (!raw) return fallback
  const n = parseFloat(raw)
  return Number.isFinite(n) ? n : fallback
}

function shapeToSegments(node: XmlNode): AbsSeg[] {
  const a = node.attrs
  if (node.tag === 'path') {
    return a.d ? parsePathData(a.d) : []
  }

  if (node.tag === 'rect') {
    const x = numAttr(a, 'x', 0)
    const y = numAttr(a, 'y', 0)
    const w = numAttr(a, 'width', 0)
    const h = numAttr(a, 'height', 0)
    if (w <= 0 || h <= 0) return []
    let rx = a.rx !== undefined ? numAttr(a, 'rx', 0) : a.ry !== undefined ? numAttr(a, 'ry', 0) : 0
    let ry = a.ry !== undefined ? numAttr(a, 'ry', 0) : rx
    rx = Math.min(Math.max(0, rx), w / 2)
    ry = Math.min(Math.max(0, ry), h / 2)
    if (rx === 0 && ry === 0) {
      return [
        { cmd: 'M', x, y },
        { cmd: 'L', x: x + w, y },
        { cmd: 'L', x: x + w, y: y + h },
        { cmd: 'L', x, y: y + h },
        { cmd: 'Z' }
      ]
    }
    const k = 0.5522847498307936
    const kx = rx * k
    const ky = ry * k
    return [
      { cmd: 'M', x: x + rx, y },
      { cmd: 'L', x: x + w - rx, y },
      { cmd: 'C', x1: x + w - rx + kx, y1: y, x2: x + w, y2: y + ry - ky, x: x + w, y: y + ry },
      { cmd: 'L', x: x + w, y: y + h - ry },
      { cmd: 'C', x1: x + w, y1: y + h - ry + ky, x2: x + w - rx + kx, y2: y + h, x: x + w - rx, y: y + h },
      { cmd: 'L', x: x + rx, y: y + h },
      { cmd: 'C', x1: x + rx - kx, y1: y + h, x2: x, y2: y + h - ry + ky, x, y: y + h - ry },
      { cmd: 'L', x, y: y + ry },
      { cmd: 'C', x1: x, y1: y + ry - ky, x2: x + rx - kx, y2: y, x: x + rx, y },
      { cmd: 'Z' }
    ]
  }

  if (node.tag === 'circle' || node.tag === 'ellipse') {
    const cx = numAttr(a, 'cx', 0)
    const cy = numAttr(a, 'cy', 0)
    const rx = node.tag === 'circle' ? numAttr(a, 'r', 0) : numAttr(a, 'rx', 0)
    const ry = node.tag === 'circle' ? rx : numAttr(a, 'ry', 0)
    if (rx <= 0 || ry <= 0) return []
    const k = 0.5522847498307936
    const kx = rx * k
    const ky = ry * k
    return [
      { cmd: 'M', x: cx + rx, y: cy },
      { cmd: 'C', x1: cx + rx, y1: cy + ky, x2: cx + kx, y2: cy + ry, x: cx, y: cy + ry },
      { cmd: 'C', x1: cx - kx, y1: cy + ry, x2: cx - rx, y2: cy + ky, x: cx - rx, y: cy },
      { cmd: 'C', x1: cx - rx, y1: cy - ky, x2: cx - kx, y2: cy - ry, x: cx, y: cy - ry },
      { cmd: 'C', x1: cx + kx, y1: cy - ry, x2: cx + rx, y2: cy - ky, x: cx + rx, y: cy },
      { cmd: 'Z' }
    ]
  }

  if (node.tag === 'line') {
    return [
      { cmd: 'M', x: numAttr(a, 'x1', 0), y: numAttr(a, 'y1', 0) },
      { cmd: 'L', x: numAttr(a, 'x2', 0), y: numAttr(a, 'y2', 0) }
    ]
  }

  if (node.tag === 'polyline' || node.tag === 'polygon') {
    const nums = (a.points?.match(/[-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?/g) || []).map(Number)
    if (nums.length < 4) return []
    const segs: AbsSeg[] = [{ cmd: 'M', x: nums[0], y: nums[1] }]
    for (let i = 2; i + 1 < nums.length; i += 2) {
      segs.push({ cmd: 'L', x: nums[i], y: nums[i + 1] })
    }
    if (node.tag === 'polygon') segs.push({ cmd: 'Z' })
    return segs
  }

  return []
}

// =========================================================================
// Stroke-to-Fill Outline Expander (converts icon strokes into closed fill paths)
// =========================================================================

interface PolySubpath {
  points: Point[]
  closed: boolean
}

function flattenSegmentsToPolylines(segs: AbsSeg[]): PolySubpath[] {
  const out: PolySubpath[] = []
  let current: Point[] = []
  let cx = 0
  let cy = 0

  const pushPt = (p: Point) => {
    const prev = current[current.length - 1]
    if (!prev || Math.hypot(p.x - prev.x, p.y - prev.y) > 0.05) {
      current.push(p)
    }
  }

  const flush = (closed: boolean) => {
    if (current.length > 0) {
      if (closed && current.length > 1) {
        const first = current[0]
        const last = current[current.length - 1]
        if (Math.hypot(first.x - last.x, first.y - last.y) < 0.1) {
          current.pop()
        }
      }
      out.push({ points: current, closed })
      current = []
    }
  }

  for (const s of segs) {
    if (s.cmd === 'M') {
      flush(false)
      current = [{ x: s.x, y: s.y }]
      cx = s.x
      cy = s.y
    } else if (s.cmd === 'L') {
      pushPt({ x: s.x, y: s.y })
      cx = s.x
      cy = s.y
    } else if (s.cmd === 'Q') {
      const approxLen = Math.hypot(s.x1 - cx, s.y1 - cy) + Math.hypot(s.x - s.x1, s.y - s.y1)
      const steps = Math.max(6, Math.min(36, Math.ceil(approxLen / 8)))
      for (let k = 1; k <= steps; k++) {
        const t = k / steps
        const mt = 1 - t
        pushPt({
          x: mt * mt * cx + 2 * mt * t * s.x1 + t * t * s.x,
          y: mt * mt * cy + 2 * mt * t * s.y1 + t * t * s.y
        })
      }
      cx = s.x
      cy = s.y
    } else if (s.cmd === 'C') {
      const approxLen =
        Math.hypot(s.x1 - cx, s.y1 - cy) +
        Math.hypot(s.x2 - s.x1, s.y2 - s.y1) +
        Math.hypot(s.x - s.x2, s.y - s.y2)
      const steps = Math.max(8, Math.min(48, Math.ceil(approxLen / 8)))
      for (let k = 1; k <= steps; k++) {
        const t = k / steps
        const mt = 1 - t
        pushPt({
          x: mt * mt * mt * cx + 3 * mt * mt * t * s.x1 + 3 * mt * t * t * s.x2 + t * t * t * s.x,
          y: mt * mt * mt * cy + 3 * mt * mt * t * s.y1 + 3 * mt * t * t * s.y2 + t * t * t * s.y
        })
      }
      cx = s.x
      cy = s.y
    } else if (s.cmd === 'Z') {
      flush(true)
    }
  }
  flush(false)
  return out
}

function unitNormal(a: Point, b: Point): Point {
  const dx = b.x - a.x
  const dy = b.y - a.y
  const len = Math.hypot(dx, dy) || 1
  return { x: -dy / len, y: dx / len }
}

function arcPoints(center: Point, radius: number, startAngle: number, endAngle: number, ccw = false): Point[] {
  let diff = endAngle - startAngle
  if (ccw) {
    while (diff > 0) diff -= 2 * Math.PI
  } else {
    while (diff < 0) diff += 2 * Math.PI
  }
  const steps = Math.max(3, Math.ceil((Math.abs(diff) / Math.PI) * 8))
  const pts: Point[] = []
  for (let i = 1; i < steps; i++) {
    const a = startAngle + (diff * i) / steps
    pts.push({ x: center.x + Math.cos(a) * radius, y: center.y + Math.sin(a) * radius })
  }
  return pts
}

function makeCircleSegs(cx: number, cy: number, r: number): AbsSeg[] {
  const k = 0.5522847498307936 * r
  return [
    { cmd: 'M', x: cx + r, y: cy },
    { cmd: 'C', x1: cx + r, y1: cy + k, x2: cx + k, y2: cy + r, x: cx, y: cy + r },
    { cmd: 'C', x1: cx - k, y1: cy + r, x2: cx - r, y2: cy + k, x: cx - r, y: cy },
    { cmd: 'C', x1: cx - r, y1: cy - k, x2: cx - k, y2: cy - r, x: cx, y: cy - r },
    { cmd: 'C', x1: cx + k, y1: cy - r, x2: cx + r, y2: cy - k, x: cx + r, y: cy },
    { cmd: 'Z' }
  ]
}

function offsetVertex(
  p: Point,
  n1: Point,
  n2: Point,
  halfW: number,
  side: 1 | -1,
  join: string,
  miterLimit: number
): Point[] {
  const a1 = { x: p.x + side * n1.x * halfW, y: p.y + side * n1.y * halfW }
  const a2 = { x: p.x + side * n2.x * halfW, y: p.y + side * n2.y * halfW }
  const dot = n1.x * n2.x + n1.y * n2.y
  if (dot > 0.995) {
    return [{ x: (a1.x + a2.x) / 2, y: (a1.y + a2.y) / 2 }]
  }
  const cross = n1.x * n2.y - n1.y * n2.x
  const isOuter = side === 1 ? cross > 0 : cross < 0

  if (!isOuter) {
    // Inner corner: use bisector clamped to prevent self-intersection
    const bx = n1.x + n2.x
    const by = n1.y + n2.y
    const bl = Math.hypot(bx, by)
    if (bl > 0.2) {
      const miterLen = Math.min(halfW * 1.4, halfW / Math.max(0.5, bl / 2))
      return [{ x: p.x + (side * bx * miterLen) / bl, y: p.y + (side * by * miterLen) / bl }]
    }
    return [a1, a2]
  }

  if (join === 'bevel') {
    return [a1, a2]
  }
  if (join === 'miter') {
    const bx = n1.x + n2.x
    const by = n1.y + n2.y
    const bl = Math.hypot(bx, by)
    const ratio = bl > 1e-4 ? 2 / bl : Infinity
    if (ratio <= miterLimit) {
      return [{ x: p.x + (side * bx * halfW * ratio) / 2, y: p.y + (side * by * halfW * ratio) / 2 }]
    }
    return [a1, a2]
  }
  // round join
  const ang1 = Math.atan2(side * n1.y, side * n1.x)
  const ang2 = Math.atan2(side * n2.y, side * n2.x)
  const mid = arcPoints(p, halfW, ang1, ang2, side === -1)
  return [a1, ...mid, a2]
}

function ptsToClosedSegs(pts: Point[]): AbsSeg[] {
  if (pts.length < 3) return []
  const segs: AbsSeg[] = [{ cmd: 'M', x: pts[0].x, y: pts[0].y }]
  for (let i = 1; i < pts.length; i++) {
    segs.push({ cmd: 'L', x: pts[i].x, y: pts[i].y })
  }
  segs.push({ cmd: 'Z' })
  return segs
}

function polygonSignedArea(pts: Point[]): number {
  let area = 0
  for (let i = 0; i < pts.length; i++) {
    const a = pts[i]
    const b = pts[(i + 1) % pts.length]
    area += a.x * b.y - b.x * a.y
  }
  return area / 2
}

function expandStrokeToFill(
  segs: AbsSeg[],
  strokeWidth: number,
  linecap: string,
  linejoin: string,
  miterLimit: number,
  align: 'center' | 'inside' = 'center'
): AbsSeg[] {
  const halfW = strokeWidth / 2
  if (halfW <= 0.01) return []
  const polys = flattenSegmentsToPolylines(segs)
  const out: AbsSeg[] = []

  for (const poly of polys) {
    const pts = poly.points
    if (pts.length === 0) continue

    // Single dot (e.g., M x y L x y with round cap)
    if (pts.length === 1) {
      if (linecap === 'round') {
        out.push(...makeCircleSegs(pts[0].x, pts[0].y, halfW))
      } else if (linecap === 'square') {
        const p = pts[0]
        out.push(
          ...ptsToClosedSegs([
            { x: p.x - halfW, y: p.y - halfW },
            { x: p.x + halfW, y: p.y - halfW },
            { x: p.x + halfW, y: p.y + halfW },
            { x: p.x - halfW, y: p.y + halfW }
          ])
        )
      }
      continue
    }

    if (poly.closed && pts.length >= 3) {
      const n = pts.length
      const normals: Point[] = []
      for (let i = 0; i < n; i++) {
        normals.push(unitNormal(pts[i], pts[(i + 1) % n]))
      }
      if (align === 'inside') {
        // Figma inside-stroke mask: outer boundary stays on original polygon, inner boundary offsets inward by halfW.
        // For screen coords (Y down), positive signed area is clockwise and unitNormal (-dy, dx) points inward (+1).
        const inwardSide: 1 | -1 = polygonSignedArea(pts) >= 0 ? 1 : -1
        const innerLoop: Point[] = []
        for (let i = 0; i < n; i++) {
          const prevN = normals[(i - 1 + n) % n]
          const nextN = normals[i]
          innerLoop.push(...offsetVertex(pts[i], prevN, nextN, halfW, inwardSide, linejoin, miterLimit))
        }
        const outerLoop = [...pts]
        innerLoop.reverse()
        out.push(...ptsToClosedSegs(outerLoop))
        out.push(...ptsToClosedSegs(innerLoop))
        continue
      }
      const leftLoop: Point[] = []
      const rightLoop: Point[] = []
      for (let i = 0; i < n; i++) {
        const prevN = normals[(i - 1 + n) % n]
        const nextN = normals[i]
        leftLoop.push(...offsetVertex(pts[i], prevN, nextN, halfW, 1, linejoin, miterLimit))
        rightLoop.push(...offsetVertex(pts[i], prevN, nextN, halfW, -1, linejoin, miterLimit))
      }
      rightLoop.reverse()
      out.push(...ptsToClosedSegs(leftLoop))
      out.push(...ptsToClosedSegs(rightLoop))
      continue
    }

    // Open polyline
    const n = pts.length
    const normals: Point[] = []
    for (let i = 0; i < n - 1; i++) {
      normals.push(unitNormal(pts[i], pts[i + 1]))
    }

    const leftPts: Point[] = []
    const rightPts: Point[] = []

    const startN = normals[0]
    const endN = normals[normals.length - 1]
    const startDir = { x: startN.y, y: -startN.x }
    const endDir = { x: endN.y, y: -endN.x }

    // Start cap & first offset points
    const p0 = pts[0]
    if (linecap === 'square') {
      leftPts.push({ x: p0.x - startDir.x * halfW + startN.x * halfW, y: p0.y - startDir.y * halfW + startN.y * halfW })
      rightPts.push({ x: p0.x - startDir.x * halfW - startN.x * halfW, y: p0.y - startDir.y * halfW - startN.y * halfW })
    } else {
      leftPts.push({ x: p0.x + startN.x * halfW, y: p0.y + startN.y * halfW })
      rightPts.push({ x: p0.x - startN.x * halfW, y: p0.y - startN.y * halfW })
    }

    for (let i = 1; i < n - 1; i++) {
      leftPts.push(...offsetVertex(pts[i], normals[i - 1], normals[i], halfW, 1, linejoin, miterLimit))
      rightPts.push(...offsetVertex(pts[i], normals[i - 1], normals[i], halfW, -1, linejoin, miterLimit))
    }

    const pLast = pts[n - 1]
    if (linecap === 'square') {
      leftPts.push({ x: pLast.x + endDir.x * halfW + endN.x * halfW, y: pLast.y + endDir.y * halfW + endN.y * halfW })
      rightPts.push({ x: pLast.x + endDir.x * halfW - endN.x * halfW, y: pLast.y + endDir.y * halfW - endN.y * halfW })
    } else {
      leftPts.push({ x: pLast.x + endN.x * halfW, y: pLast.y + endN.y * halfW })
      rightPts.push({ x: pLast.x - endN.x * halfW, y: pLast.y - endN.y * halfW })
    }

    const contour: Point[] = [...leftPts]
    if (linecap === 'round') {
      const endA1 = Math.atan2(endN.y, endN.x)
      const endA2 = Math.atan2(-endN.y, -endN.x)
      contour.push(...arcPoints(pLast, halfW, endA1, endA2, true))
    }
    rightPts.reverse()
    contour.push(...rightPts)
    if (linecap === 'round') {
      const startA1 = Math.atan2(-startN.y, -startN.x)
      const startA2 = Math.atan2(startN.y, startN.x)
      contour.push(...arcPoints(p0, halfW, startA1, startA2, true))
    }

    out.push(...ptsToClosedSegs(contour))
  }

  return out
}

// =========================================================================
// Main Normalization Pipeline
// =========================================================================

const SHAPE_TAGS = new Set(['path', 'rect', 'circle', 'ellipse', 'line', 'polyline', 'polygon'])
const UNSUPPORTED_WARN_TAGS = new Set(['lineargradient', 'radialgradient', 'filter', 'mask', 'clippath', 'image', 'text', 'foreignobject'])
const SKIP_CONTAINER_TAGS = new Set(['defs', 'style', 'title', 'desc', 'metadata', 'clippath', 'mask', 'filter', 'lineargradient', 'radialgradient'])

function resolveNodeStyle(
  node: XmlNode,
  parent: InheritedStyle,
  cssRules: Map<string, Record<string, string>>
): InheritedStyle {
  const merged: Record<string, string> = {}

  const tagRule = cssRules.get(node.tag)
  if (tagRule) Object.assign(merged, tagRule)

  if (node.attrs.class) {
    for (const cls of node.attrs.class.split(/\s+/)) {
      const r = cssRules.get(`.${cls.trim()}`)
      if (r) Object.assign(merged, r)
    }
  }
  if (node.attrs.id) {
    const idRule = cssRules.get(`#${node.attrs.id.trim()}`)
    if (idRule) Object.assign(merged, idRule)
  }
  for (const [k, v] of Object.entries(node.attrs)) {
    merged[k.toLowerCase()] = v
  }
  if (node.attrs.style) {
    Object.assign(merged, parseCssDeclarations(node.attrs.style))
  }

  const parseNum = (val: string | undefined, fb: number) => {
    if (!val) return fb
    const trimmed = val.trim()
    const n = parseFloat(trimmed)
    return Number.isFinite(n) ? n : fb
  }

  const parseOpacity = (val: string | undefined, fb: number) => {
    if (!val) return fb
    const trimmed = val.trim()
    const n = parseFloat(trimmed)
    if (!Number.isFinite(n)) return fb
    return Math.max(0, Math.min(1, trimmed.endsWith('%') ? n / 100 : n))
  }

  const rawFill = merged['fill'] ?? parent.fill
  const parsedFill = parseColorWithAlpha(rawFill)
  const rawStroke = merged['stroke'] ?? parent.stroke
  const parsedStroke = parseColorWithAlpha(rawStroke)

  const baseFillOpacity = parseOpacity(merged['fill-opacity'], parent.fillOpacity)
  const baseStrokeOpacity = parseOpacity(merged['stroke-opacity'], parent.strokeOpacity)

  return {
    fill: parsedFill.color,
    fillRule: (merged['fill-rule'] || merged['clip-rule'] || parent.fillRule).toLowerCase(),
    fillOpacity: merged['fill'] !== undefined ? baseFillOpacity * parsedFill.alpha : baseFillOpacity,
    stroke: parsedStroke.color,
    strokeWidth: parseNum(merged['stroke-width'], parent.strokeWidth),
    strokeLinecap: (merged['stroke-linecap'] || parent.strokeLinecap).toLowerCase(),
    strokeLinejoin: (merged['stroke-linejoin'] || parent.strokeLinejoin).toLowerCase(),
    strokeMiterlimit: parseNum(merged['stroke-miterlimit'], parent.strokeMiterlimit),
    strokeOpacity: merged['stroke'] !== undefined ? baseStrokeOpacity * parsedStroke.alpha : baseStrokeOpacity,
    opacity: parent.opacity * parseOpacity(merged['opacity'], 1),
    display: (merged['display'] || parent.display).toLowerCase(),
    visibility: (merged['visibility'] || parent.visibility).toLowerCase()
  }
}

function parseViewBox(svgNode: XmlNode): { minX: number; minY: number; width: number; height: number; raw: string } {
  const vb = svgNode.attrs.viewBox || svgNode.attrs.viewbox
  if (vb) {
    const nums = (vb.match(/[-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?/g) || []).map(Number)
    if (nums.length >= 4 && nums[2] > 0 && nums[3] > 0) {
      return { minX: nums[0], minY: nums[1], width: nums[2], height: nums[3], raw: vb.trim() }
    }
  }
  const w = numAttr(svgNode.attrs, 'width', 0)
  const h = numAttr(svgNode.attrs, 'height', 0)
  if (w > 0 && h > 0) {
    return { minX: 0, minY: 0, width: w, height: h, raw: '' }
  }
  return { minX: 0, minY: 0, width: 1024, height: 1024, raw: '' }
}

function isNoneColor(c: string): boolean {
  const s = c.trim().toLowerCase()
  return s === '' || s === 'none' || s === 'transparent'
}

export function normalizeSvgForIconfont(rawSvg: string, options: SvgNormalizeOptions = {}): SvgNormalizeResult {
  const targetSize = options.targetSize ?? 1024
  const paddingPercent = Math.max(0, Math.min(25, options.paddingPercent ?? 0))
  const colorMode: SvgColorMode = options.colorMode ?? 'strip'
  const outlineStroke = options.outlineStroke ?? true
  const precision = options.precision ?? 2

  const originalBytes = new TextEncoder().encode(rawSvg).length
  const issues: SvgAuditIssue[] = []
  const issueSet = new Set<string>()
  const addIssue = (code: string, severity: 'fixed' | 'warn', message: string) => {
    if (issueSet.has(code)) return
    issueSet.add(code)
    issues.push({ code, severity, message })
  }

  if (!rawSvg || !rawSvg.trim()) {
    return {
      ok: false,
      outputSvg: '',
      originalViewBox: '',
      normalizedViewBox: `0 0 ${targetSize} ${targetSize}`,
      pathCount: 0,
      originalBytes,
      outputBytes: 0,
      issues: [],
      error: 'SVG 内容为空'
    }
  }

  if (/<\?xml|<!DOCTYPE|<!--|<metadata|<title|<desc/i.test(rawSvg)) {
    addIssue('metadata', 'fixed', '已清理 XML 声明、注释或设计软件元数据标签')
  }

  const svgRoot = parseSvgXml(rawSvg)
  if (!svgRoot) {
    return {
      ok: false,
      outputSvg: '',
      originalViewBox: '',
      normalizedViewBox: `0 0 ${targetSize} ${targetSize}`,
      pathCount: 0,
      originalBytes,
      outputBytes: 0,
      issues,
      error: '未找到有效的 <svg> 根节点'
    }
  }

  const vb = parseViewBox(svgRoot)
  if (!vb.raw) {
    addIssue('missing-viewbox', 'fixed', `缺少 viewBox，已根据画布尺寸补全并归一化到 0 0 ${targetSize} ${targetSize}`)
  } else if (vb.width !== targetSize || vb.height !== targetSize || vb.minX !== 0 || vb.minY !== 0) {
    addIssue('viewbox-scale', 'fixed', `已将 viewBox (${vb.raw}) 等比居中归一化到 0 0 ${targetSize} ${targetSize}`)
  }

  // Compute uniform scale + centering transform to targetSize x targetSize with optional padding
  const pad = (targetSize * paddingPercent) / 100
  const innerSize = targetSize - pad * 2
  const scale = innerSize / Math.max(vb.width, vb.height)
  const tx = pad + (innerSize - vb.width * scale) / 2 - vb.minX * scale
  const ty = pad + (innerSize - vb.height * scale) / 2 - vb.minY * scale
  const viewBoxMatrix: Matrix = [scale, 0, 0, scale, tx, ty]

  const cssRules = new Map<string, Record<string, string>>()
  extractStyleRules(svgRoot, cssRules)
  if (cssRules.size > 0) {
    addIssue('style-tag', 'fixed', '已将 <style> 样式类内联解析并移除 <style> 标签')
  }

  const idMap = new Map<string, XmlNode>()
  indexNodesById(svgRoot, idMap)

  const baseStyle: InheritedStyle = {
    fill: '#000000',
    fillRule: '',
    fillOpacity: 1,
    stroke: 'none',
    strokeWidth: 1,
    strokeLinecap: 'butt',
    strokeLinejoin: 'miter',
    strokeMiterlimit: 4,
    strokeOpacity: 1,
    opacity: 1,
    display: '',
    visibility: ''
  }

  const rootStyle = resolveNodeStyle(svgRoot, baseStyle, cssRules)

  interface EmittedPath {
    d: string
    fill: string
    fillRule: string
    opacity: number
  }

  const emittedPaths: EmittedPath[] = []
  let convertedShapes = 0
  let flattenedTransforms = 0
  let removedPlaceholders = 0
  let expandedStrokes = 0
  let strippedColors = 0

  let expandedUseCount = 0

  const isInsideStrokeMask = (maskAttr: string | undefined): boolean => {
    if (!maskAttr) return false
    const m = /url\(\s*['"]?#([^)'"]+)['"]?\s*\)/i.exec(maskAttr)
    if (!m) return false
    const maskId = m[1]
    if (/inside/i.test(maskId)) return true
    const maskNode = idMap.get(maskId)
    return Boolean(maskNode && maskNode.tag === 'mask' && maskNode.children.length === 1)
  }

  const walk = (node: XmlNode, parentStyle: InheritedStyle, parentMatrix: Matrix, activeMask = '', depth = 0) => {
    if (depth > 16) return
    if (SKIP_CONTAINER_TAGS.has(node.tag)) {
      if (UNSUPPORTED_WARN_TAGS.has(node.tag)) {
        addIssue(
          `unsupported-${node.tag}`,
          'warn',
          `原 SVG 包含 iconfont 不支持的 <${node.tag}> 元素，已跳过（如视觉缺失请在设计软件中转为普通路径）`
        )
      }
      return
    }

    if (UNSUPPORTED_WARN_TAGS.has(node.tag)) {
      addIssue(
        `unsupported-${node.tag}`,
        'warn',
        `原 SVG 包含 iconfont 不支持的 <${node.tag}> 元素，已跳过（如视觉缺失请在设计软件中转为普通路径）`
      )
      return
    }

    const style = resolveNodeStyle(node, parentStyle, cssRules)
    if (style.display === 'none' || style.visibility === 'hidden' || style.opacity <= 0.001) {
      removedPlaceholders++
      return
    }

    let mat = parentMatrix
    if (node.attrs.transform) {
      flattenedTransforms++
      mat = mulMatrix(parentMatrix, parseTransform(node.attrs.transform))
    }

    const nodeMask = node.attrs.mask || activeMask

    // Resolve <use href="#id" /> / <use xlink:href="#id" />
    if (node.tag === 'use') {
      const href = (node.attrs.href || node.attrs['xlink:href'] || '').trim()
      if (href.startsWith('#')) {
        const refNode = idMap.get(href.slice(1))
        if (refNode) {
          expandedUseCount++
          const ux = numAttr(node.attrs, 'x', 0)
          const uy = numAttr(node.attrs, 'y', 0)
          const useMat = ux !== 0 || uy !== 0 ? mulMatrix(mat, [1, 0, 0, 1, ux, uy]) : mat
          walk(refNode, style, useMat, nodeMask, depth + 1)
        }
      }
      return
    }

    if (SHAPE_TAGS.has(node.tag)) {
      const hasFill = !isNoneColor(style.fill) && style.fillOpacity > 0.001
      const hasStroke = !isNoneColor(style.stroke) && style.strokeWidth > 0 && style.strokeOpacity > 0.001

      if (!hasFill && !hasStroke) {
        removedPlaceholders++
        return
      }

      if (style.fill.startsWith('url(') || style.stroke.startsWith('url(')) {
        addIssue('gradient-ref', 'warn', '检测到渐变引用 (url(#...))，iconfont 字体模式不支持渐变，已提取首色与透明度回退')
      }

      if (node.tag !== 'path') {
        convertedShapes++
      }

      const rawSegs = shapeToSegments(node)
      if (rawSegs.length === 0) return
      const finalSegs = transformSegments(rawSegs, mat)

      if (hasFill) {
        const d = serializeSegments(finalSegs, precision)
        if (d) {
          let fillCol = style.fill
          let fillAlpha = style.opacity * style.fillOpacity
          if (style.fill.startsWith('url(')) {
            const fb = resolveGradientFallback(style.fill, idMap)
            fillCol = fb.color
            fillAlpha *= fb.alpha
          }
          emittedPaths.push({
            d,
            fill: fillCol,
            fillRule: style.fillRule,
            opacity: Math.max(0, Math.min(1, fillAlpha))
          })
        }
      }

      if (hasStroke) {
        if (outlineStroke) {
          const scaledStrokeW = style.strokeWidth * avgScale(mat)
          const strokeAlign = isInsideStrokeMask(nodeMask) ? 'inside' : 'center'
          const strokeSegs = expandStrokeToFill(
            finalSegs,
            scaledStrokeW,
            style.strokeLinecap,
            style.strokeLinejoin,
            style.strokeMiterlimit,
            strokeAlign
          )
          const d = serializeSegments(strokeSegs, precision)
          if (d) {
            expandedStrokes++
            let strokeCol = style.stroke
            let strokeAlpha = style.opacity * style.strokeOpacity
            if (style.stroke.startsWith('url(')) {
              const fb = resolveGradientFallback(style.stroke, idMap)
              strokeCol = fb.color
              strokeAlpha *= fb.alpha
            }
            emittedPaths.push({
              d,
              fill: strokeCol,
              fillRule: 'evenodd',
              opacity: Math.max(0, Math.min(1, strokeAlpha))
            })
          }
        } else {
          addIssue('stroke-kept', 'warn', '检测到 stroke 描边且未开启「描边转轮廓」，上传 iconfont 字体模式可能会丢失线条')
        }
      }
      return
    }

    if (node.tag === 'g') {
      addIssue('flatten-g', 'fixed', '已拍平嵌套 <g> 分组并合并继承样式')
    }

    for (const child of node.children) {
      walk(child, style, mat, nodeMask, depth + 1)
    }
  }

  for (const child of svgRoot.children) {
    walk(child, rootStyle, viewBoxMatrix, '', 0)
  }

  if (expandedUseCount > 0) {
    addIssue('expand-use', 'fixed', `已展开 ${expandedUseCount} 处 <use> 复用路径引用（保留半透明填充与图层）`)
  }

  if (convertedShapes > 0) {
    addIssue('shapes-to-path', 'fixed', `已将 ${convertedShapes} 个基本图形（rect/circle/line 等）转为标准 <path>`)
  }
  if (flattenedTransforms > 0) {
    addIssue('bake-transform', 'fixed', `已将 ${flattenedTransforms} 处 transform 矩阵变换烘焙进路径坐标`)
  }
  if (removedPlaceholders > 0) {
    addIssue('remove-placeholder', 'fixed', `已剔除 ${removedPlaceholders} 个透明占位底框或隐藏节点（避免上传后变实心黑块）`)
  }
  if (expandedStrokes > 0) {
    addIssue('outline-stroke', 'fixed', `已将 ${expandedStrokes} 处 stroke 描边转为闭合填充轮廓（兼容 iconfont 字体模式）`)
  }

  if (emittedPaths.length === 0) {
    return {
      ok: false,
      outputSvg: '',
      originalViewBox: vb.raw,
      normalizedViewBox: `0 0 ${targetSize} ${targetSize}`,
      pathCount: 0,
      originalBytes,
      outputBytes: 0,
      issues,
      error: '未提取到任何可见图形路径（可能全为不支持的位图/文字或被完全隐藏）'
    }
  }

  const pathLines = emittedPaths.map((p) => {
    const attrs: string[] = [`d="${p.d}"`]
    if (colorMode === 'keep') {
      if (p.fill && p.fill.toLowerCase() !== 'currentcolor') {
        attrs.push(`fill="${p.fill}"`)
      }
    } else if (colorMode === 'currentColor') {
      attrs.push('fill="currentColor"')
      if (p.fill && p.fill.toLowerCase() !== 'currentcolor') strippedColors++
    } else {
      // 'strip' mode: omit fill so iconfont treats it as recolorable monochrome glyph
      if (p.fill && p.fill.toLowerCase() !== 'currentcolor') strippedColors++
    }
    if (p.fillRule === 'evenodd') {
      attrs.push('fill-rule="evenodd"')
    }
    if (p.opacity < 0.995) {
      attrs.push(`fill-opacity="${fmtNum(p.opacity, 3)}"`)
    }
    return `  <path ${attrs.join(' ')} />`
  })

  if (strippedColors > 0 && colorMode !== 'keep') {
    addIssue(
      'strip-fill',
      'fixed',
      colorMode === 'strip'
        ? '已移除固定 fill 颜色值（适配 iconfont 单色图标 CSS 自由改色）'
        : '已统一替换为 fill="currentColor"'
    )
  }

  const normalizedViewBox = `0 0 ${targetSize} ${targetSize}`
  const outputSvg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${normalizedViewBox}" width="${targetSize}" height="${targetSize}">\n${pathLines.join('\n')}\n</svg>`
  const outputBytes = new TextEncoder().encode(outputSvg).length

  return {
    ok: true,
    outputSvg,
    originalViewBox: vb.raw || `${vb.width}×${vb.height}`,
    normalizedViewBox,
    pathCount: emittedPaths.length,
    originalBytes,
    outputBytes,
    issues
  }
}
