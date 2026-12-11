export type ConflictChoice = 'none' | 'ours' | 'theirs' | 'both_ours_first' | 'both_theirs_first'

export interface CommonSegment {
  type: 'common'
  lines: string[]
}

export interface ConflictSegment {
  type: 'conflict'
  id: number
  oursLabel: string
  theirsLabel: string
  oursLines: string[]
  baseLines: string[]
  theirsLines: string[]
  rawLines: string[]
  choice: ConflictChoice
}

export type ConflictSegmentItem = CommonSegment | ConflictSegment

export interface ParsedConflictFile {
  eol: '\r\n' | '\n'
  hasTrailingNewline: boolean
  segments: ConflictSegmentItem[]
  conflictCount: number
}

const OPEN_RE = /^<{7}(?:\s+(.*))?$/
const BASE_RE = /^\|{7}(?:\s+(.*))?$/
const MID_RE = /^={7}$/
const CLOSE_RE = /^>{7}(?:\s+(.*))?$/

export function parseConflictContent(rawText: string): ParsedConflictFile {
  const eol: '\r\n' | '\n' = rawText.includes('\r\n') ? '\r\n' : '\n'
  const normalized = rawText.replace(/\r\n/g, '\n')
  const hasTrailingNewline = normalized.endsWith('\n')
  const stripped = hasTrailingNewline ? normalized.slice(0, -1) : normalized
  const allLines = stripped === '' && !hasTrailingNewline ? [] : stripped.split('\n')

  const segments: ConflictSegmentItem[] = []
  let commonBuf: string[] = []
  let conflictId = 0

  const flushCommon = () => {
    if (commonBuf.length > 0) {
      segments.push({ type: 'common', lines: commonBuf })
      commonBuf = []
    }
  }

  let i = 0
  while (i < allLines.length) {
    const openMatch = allLines[i].match(OPEN_RE)
    if (!openMatch) {
      commonBuf.push(allLines[i])
      i++
      continue
    }

    // Attempt to parse full conflict block
    const startIdx = i
    const oursLabel = (openMatch[1] || 'HEAD').trim()
    const oursLines: string[] = []
    const baseLines: string[] = []
    const theirsLines: string[] = []
    let section: 'ours' | 'base' | 'theirs' = 'ours'
    let foundMid = false
    let closeIdx = -1
    let theirsLabel = 'Incoming'

    i++
    while (i < allLines.length) {
      const line = allLines[i]
      if (section === 'ours' && BASE_RE.test(line)) {
        section = 'base'
        i++
        continue
      }
      if ((section === 'ours' || section === 'base') && MID_RE.test(line)) {
        section = 'theirs'
        foundMid = true
        i++
        continue
      }
      const closeMatch = line.match(CLOSE_RE)
      if (foundMid && closeMatch) {
        closeIdx = i
        theirsLabel = (closeMatch[1] || 'Incoming').trim()
        i++
        break
      }
      if (section === 'ours') oursLines.push(line)
      else if (section === 'base') baseLines.push(line)
      else theirsLines.push(line)
      i++
    }

    if (closeIdx < 0) {
      // Malformed marker without closing >>>>>>>, preserve lines as-is
      for (let k = startIdx; k < allLines.length; k++) {
        commonBuf.push(allLines[k])
      }
      break
    }

    flushCommon()
    conflictId++
    segments.push({
      type: 'conflict',
      id: conflictId,
      oursLabel,
      theirsLabel,
      oursLines,
      baseLines,
      theirsLines,
      rawLines: allLines.slice(startIdx, closeIdx + 1),
      choice: 'none'
    })
  }

  flushCommon()

  return {
    eol,
    hasTrailingNewline,
    segments,
    conflictCount: conflictId
  }
}

export function buildMergedContent(parsed: ParsedConflictFile): string {
  const outLines: string[] = []
  for (const seg of parsed.segments) {
    if (seg.type === 'common') {
      outLines.push(...seg.lines)
      continue
    }
    switch (seg.choice) {
      case 'ours':
        outLines.push(...seg.oursLines)
        break
      case 'theirs':
        outLines.push(...seg.theirsLines)
        break
      case 'both_ours_first':
        outLines.push(...seg.oursLines, ...seg.theirsLines)
        break
      case 'both_theirs_first':
        outLines.push(...seg.theirsLines, ...seg.oursLines)
        break
      case 'none':
      default:
        outLines.push(...seg.rawLines)
        break
    }
  }
  const joined = outLines.join(parsed.eol)
  if (parsed.hasTrailingNewline && (outLines.length > 0 || joined.length > 0)) {
    return joined + parsed.eol
  }
  return joined
}

export function countUnresolvedMarkers(text: string): number {
  const lines = text.replace(/\r\n/g, '\n').split('\n')
  let opens = 0
  let closes = 0
  for (const line of lines) {
    if (OPEN_RE.test(line)) opens++
    else if (CLOSE_RE.test(line)) closes++
  }
  return Math.max(opens, closes)
}
