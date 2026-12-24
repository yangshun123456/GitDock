import type { BlameLine } from '../api/wails'

export interface BlameDisplayLine extends BlameLine {
  sameAsPrev: boolean
  accentColor: string
  shortDate: string
  fullDateTime: string
}

export interface LineLookupDoc {
  lineAt(pos: number): { number: number; from: number }
}

const BLAME_PALETTE = [
  '#4c8bf5',
  '#3fb6c6',
  '#4caf7d',
  '#d29922',
  '#a371f7',
  '#e06c75',
  '#56b6c2',
  '#e5a04b',
  '#6cb6ff',
  '#7ee787'
]

function pad2(n: number): string {
  return n < 10 ? `0${n}` : `${n}`
}

export function formatBlameDate(timestamp: number): string {
  if (!timestamp || !Number.isFinite(timestamp) || timestamp <= 0) return ''
  const d = new Date(timestamp * 1000)
  return `${d.getFullYear()}/${pad2(d.getMonth() + 1)}/${pad2(d.getDate())}`
}

export function formatCommitDateTime(timestamp: number): string {
  if (!timestamp || !Number.isFinite(timestamp) || timestamp <= 0) return ''
  const d = new Date(timestamp * 1000)
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}

export function pickBlameAccentColor(hash: string, isUncommitted: boolean): string {
  if (isUncommitted || !hash) {
    return '#d29922'
  }
  let acc = 0
  for (let i = 0; i < Math.min(hash.length, 12); i++) {
    acc = (acc * 31 + hash.charCodeAt(i)) >>> 0
  }
  return BLAME_PALETTE[acc % BLAME_PALETTE.length]
}

export function buildBlameLineMap(lines: BlameLine[]): Map<number, BlameDisplayLine> {
  const map = new Map<number, BlameDisplayLine>()
  let prevHash = ''
  let prevLineNo = -1
  for (const item of lines) {
    const sameAsPrev = Boolean(item.hash && item.hash === prevHash && item.line === prevLineNo + 1)
    map.set(item.line, {
      ...item,
      sameAsPrev,
      accentColor: pickBlameAccentColor(item.hash, item.isUncommitted),
      shortDate: item.isUncommitted ? '未提交' : formatBlameDate(item.timestamp),
      fullDateTime: item.isUncommitted ? '本地未提交修改' : formatCommitDateTime(item.timestamp)
    })
    prevHash = item.hash
    prevLineNo = item.line
  }
  return map
}

export function resolveSelectionLineRange(
  doc: LineLookupDoc,
  from: number,
  to: number
): { startLine: number; endLine: number } | null {
  if (from === to) return null
  const startPos = Math.min(from, to)
  const endPos = Math.max(from, to)
  const startInfo = doc.lineAt(startPos)
  let endInfo = doc.lineAt(endPos)
  if (endPos > startPos && endInfo.from === endPos && endInfo.number > startInfo.number) {
    endInfo = doc.lineAt(endPos - 1)
  }
  return {
    startLine: startInfo.number,
    endLine: Math.max(startInfo.number, endInfo.number)
  }
}
