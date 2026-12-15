export type DiffRowKind = 'equal' | 'delete' | 'insert' | 'modify'

export interface InlineSegment {
  text: string
  changed: boolean
}

export interface SideBySideDiffRow {
  index: number
  kind: DiffRowKind
  leftLineNo: number | null
  rightLineNo: number | null
  leftText: string
  rightText: string
  leftSegments?: InlineSegment[]
  rightSegments?: InlineSegment[]
}

export interface DiffStats {
  equal: number
  modify: number
  insert: number
  delete: number
}

export interface SideBySideDiffResult {
  rows: SideBySideDiffRow[]
  stats: DiffStats
  identical: boolean
  changeIndices: number[]
}

export interface DiffCompareOptions {
  ignoreWhitespace?: boolean
  ignoreCase?: boolean
}

export type CollapsedDisplayItem =
  | { type: 'row'; row: SideBySideDiffRow }
  | { type: 'gap'; id: string; hiddenCount: number; startRowIndex: number; endRowIndex: number }

function normalizeForCompare(line: string, opts: DiffCompareOptions): string {
  let out = line
  if (opts.ignoreWhitespace) {
    out = out.trim().replace(/\s+/g, ' ')
  }
  if (opts.ignoreCase) {
    out = out.toLowerCase()
  }
  return out
}

function splitLines(text: string): string[] {
  if (text === '') return []
  return text.replace(/\r\n/g, '\n').replace(/\r/g, '\n').split('\n')
}

interface RawOp {
  kind: 'equal' | 'delete' | 'insert'
  leftIdx?: number
  rightIdx?: number
}

function computeLineOps(leftNorm: string[], rightNorm: string[]): RawOp[] {
  const n = leftNorm.length
  const m = rightNorm.length

  // Strip common prefix and suffix first for near-instant diffs on large files
  let prefix = 0
  while (prefix < n && prefix < m && leftNorm[prefix] === rightNorm[prefix]) {
    prefix++
  }
  let suffix = 0
  while (
    suffix < n - prefix &&
    suffix < m - prefix &&
    leftNorm[n - 1 - suffix] === rightNorm[m - 1 - suffix]
  ) {
    suffix++
  }

  const ops: RawOp[] = []
  for (let i = 0; i < prefix; i++) {
    ops.push({ kind: 'equal', leftIdx: i, rightIdx: i })
  }

  const midN = n - prefix - suffix
  const midM = m - prefix - suffix

  if (midN === 0) {
    for (let j = 0; j < midM; j++) {
      ops.push({ kind: 'insert', rightIdx: prefix + j })
    }
  } else if (midM === 0) {
    for (let i = 0; i < midN; i++) {
      ops.push({ kind: 'delete', leftIdx: prefix + i })
    }
  } else if (midN * midM <= 1_600_000) {
    // Exact LCS DP table over the differing middle window
    const stride = midM + 1
    const dp = new Uint32Array((midN + 1) * stride)
    for (let i = midN - 1; i >= 0; i--) {
      const rowOffset = i * stride
      const nextRowOffset = (i + 1) * stride
      const a = leftNorm[prefix + i]
      for (let j = midM - 1; j >= 0; j--) {
        if (a === rightNorm[prefix + j]) {
          dp[rowOffset + j] = dp[nextRowOffset + j + 1] + 1
        } else {
          const down = dp[nextRowOffset + j]
          const right = dp[rowOffset + j + 1]
          dp[rowOffset + j] = down >= right ? down : right
        }
      }
    }
    let i = 0
    let j = 0
    while (i < midN && j < midM) {
      if (leftNorm[prefix + i] === rightNorm[prefix + j]) {
        ops.push({ kind: 'equal', leftIdx: prefix + i, rightIdx: prefix + j })
        i++
        j++
      } else if (dp[(i + 1) * stride + j] >= dp[i * stride + j + 1]) {
        ops.push({ kind: 'delete', leftIdx: prefix + i })
        i++
      } else {
        ops.push({ kind: 'insert', rightIdx: prefix + j })
        j++
      }
    }
    while (i < midN) {
      ops.push({ kind: 'delete', leftIdx: prefix + i })
      i++
    }
    while (j < midM) {
      ops.push({ kind: 'insert', rightIdx: prefix + j })
      j++
    }
  } else {
    // Fallback for huge completely-divergent files so browser memory stays bounded
    for (let i = 0; i < midN; i++) {
      ops.push({ kind: 'delete', leftIdx: prefix + i })
    }
    for (let j = 0; j < midM; j++) {
      ops.push({ kind: 'insert', rightIdx: prefix + j })
    }
  }

  for (let k = 0; k < suffix; k++) {
    ops.push({ kind: 'equal', leftIdx: n - suffix + k, rightIdx: m - suffix + k })
  }

  return ops
}

function mergeSegments(segs: InlineSegment[]): InlineSegment[] {
  const out: InlineSegment[] = []
  for (const s of segs) {
    if (!s.text) continue
    const prev = out[out.length - 1]
    if (prev && prev.changed === s.changed) {
      prev.text += s.text
    } else {
      out.push({ ...s })
    }
  }
  return out
}

export function computeInlineSegments(leftLine: string, rightLine: string): {
  left: InlineSegment[]
  right: InlineSegment[]
} {
  if (leftLine === rightLine) {
    return {
      left: leftLine ? [{ text: leftLine, changed: false }] : [],
      right: rightLine ? [{ text: rightLine, changed: false }] : []
    }
  }

  // Common prefix & suffix trim
  let pre = 0
  const maxPre = Math.min(leftLine.length, rightLine.length)
  while (pre < maxPre && leftLine[pre] === rightLine[pre]) {
    pre++
  }

  let suf = 0
  const maxSuf = Math.min(leftLine.length - pre, rightLine.length - pre)
  while (suf < maxSuf && leftLine[leftLine.length - 1 - suf] === rightLine[rightLine.length - 1 - suf]) {
    suf++
  }

  const lMid = leftLine.slice(pre, leftLine.length - suf)
  const rMid = rightLine.slice(pre, rightLine.length - suf)

  const leftSegs: InlineSegment[] = []
  const rightSegs: InlineSegment[] = []

  if (pre > 0) {
    leftSegs.push({ text: leftLine.slice(0, pre), changed: false })
    rightSegs.push({ text: rightLine.slice(0, pre), changed: false })
  }

  if (lMid.length > 0 && rMid.length > 0 && lMid.length * rMid.length <= 250_000) {
    const n = lMid.length
    const m = rMid.length
    const stride = m + 1
    const dp = new Uint16Array((n + 1) * stride)
    for (let i = n - 1; i >= 0; i--) {
      const rowOff = i * stride
      const nextOff = (i + 1) * stride
      const ch = lMid[i]
      for (let j = m - 1; j >= 0; j--) {
        if (ch === rMid[j]) {
          dp[rowOff + j] = dp[nextOff + j + 1] + 1
        } else {
          const d = dp[nextOff + j]
          const r = dp[rowOff + j + 1]
          dp[rowOff + j] = d >= r ? d : r
        }
      }
    }
    let i = 0
    let j = 0
    while (i < n && j < m) {
      if (lMid[i] === rMid[j]) {
        leftSegs.push({ text: lMid[i], changed: false })
        rightSegs.push({ text: rMid[j], changed: false })
        i++
        j++
      } else if (dp[(i + 1) * stride + j] >= dp[i * stride + j + 1]) {
        leftSegs.push({ text: lMid[i], changed: true })
        i++
      } else {
        rightSegs.push({ text: rMid[j], changed: true })
        j++
      }
    }
    while (i < n) {
      leftSegs.push({ text: lMid[i], changed: true })
      i++
    }
    while (j < m) {
      rightSegs.push({ text: rMid[j], changed: true })
      j++
    }
  } else {
    if (lMid) leftSegs.push({ text: lMid, changed: true })
    if (rMid) rightSegs.push({ text: rMid, changed: true })
  }

  if (suf > 0) {
    leftSegs.push({ text: leftLine.slice(leftLine.length - suf), changed: false })
    rightSegs.push({ text: rightLine.slice(rightLine.length - suf), changed: false })
  }

  return {
    left: mergeSegments(leftSegs),
    right: mergeSegments(rightSegs)
  }
}

export function buildSideBySideDiff(
  leftText: string,
  rightText: string,
  options: DiffCompareOptions = {}
): SideBySideDiffResult {
  const leftLines = splitLines(leftText)
  const rightLines = splitLines(rightText)
  const leftNorm = leftLines.map((l) => normalizeForCompare(l, options))
  const rightNorm = rightLines.map((l) => normalizeForCompare(l, options))

  const ops = computeLineOps(leftNorm, rightNorm)
  const rows: SideBySideDiffRow[] = []
  const stats: DiffStats = { equal: 0, modify: 0, insert: 0, delete: 0 }
  const changeIndices: number[] = []

  let idx = 0
  while (idx < ops.length) {
    const op = ops[idx]
    if (op.kind === 'equal') {
      const li = op.leftIdx!
      const ri = op.rightIdx!
      rows.push({
        index: rows.length,
        kind: 'equal',
        leftLineNo: li + 1,
        rightLineNo: ri + 1,
        leftText: leftLines[li],
        rightText: rightLines[ri]
      })
      stats.equal++
      idx++
      continue
    }

    // Collect contiguous delete/insert block and pair them side-by-side as modify rows
    const dels: number[] = []
    const ins: number[] = []
    while (idx < ops.length && ops[idx].kind !== 'equal') {
      if (ops[idx].kind === 'delete') dels.push(ops[idx].leftIdx!)
      else ins.push(ops[idx].rightIdx!)
      idx++
    }

    const pairCount = Math.max(dels.length, ins.length)
    const hunkStartRow = rows.length
    changeIndices.push(hunkStartRow)

    for (let k = 0; k < pairCount; k++) {
      const hasL = k < dels.length
      const hasR = k < ins.length
      if (hasL && hasR) {
        const lStr = leftLines[dels[k]]
        const rStr = rightLines[ins[k]]
        const segs = computeInlineSegments(lStr, rStr)
        rows.push({
          index: rows.length,
          kind: 'modify',
          leftLineNo: dels[k] + 1,
          rightLineNo: ins[k] + 1,
          leftText: lStr,
          rightText: rStr,
          leftSegments: segs.left,
          rightSegments: segs.right
        })
        stats.modify++
      } else if (hasL) {
        rows.push({
          index: rows.length,
          kind: 'delete',
          leftLineNo: dels[k] + 1,
          rightLineNo: null,
          leftText: leftLines[dels[k]],
          rightText: ''
        })
        stats.delete++
      } else {
        rows.push({
          index: rows.length,
          kind: 'insert',
          leftLineNo: null,
          rightLineNo: ins[k] + 1,
          leftText: '',
          rightText: rightLines[ins[k]]
        })
        stats.insert++
      }
    }
  }

  return {
    rows,
    stats,
    identical: stats.modify === 0 && stats.insert === 0 && stats.delete === 0,
    changeIndices
  }
}

function sortObjectKeysDeep(val: unknown): unknown {
  if (Array.isArray(val)) {
    return val.map(sortObjectKeysDeep)
  }
  if (val && typeof val === 'object') {
    const src = val as Record<string, unknown>
    const out: Record<string, unknown> = {}
    for (const k of Object.keys(src).sort((a, b) => a.localeCompare(b))) {
      out[k] = sortObjectKeysDeep(src[k])
    }
    return out
  }
  return val
}

export function normalizeJsonForDiff(
  raw: string,
  sortKeys = true,
  indent = 2
): { ok: boolean; text: string; error?: string } {
  const trimmed = raw.trim()
  if (!trimmed) {
    return { ok: true, text: '' }
  }
  try {
    const parsed: unknown = JSON.parse(trimmed)
    const normalized = sortKeys ? sortObjectKeysDeep(parsed) : parsed
    return { ok: true, text: JSON.stringify(normalized, null, indent) }
  } catch (err) {
    return {
      ok: false,
      text: raw,
      error: err instanceof Error ? err.message : String(err)
    }
  }
}

export function collapseEqualRows(rows: SideBySideDiffRow[], contextLines = 2): CollapsedDisplayItem[] {
  if (rows.length === 0) return []
  const visible = new Array<boolean>(rows.length).fill(false)
  let anyChange = false

  for (let i = 0; i < rows.length; i++) {
    if (rows[i].kind !== 'equal') {
      anyChange = true
      const start = Math.max(0, i - contextLines)
      const end = Math.min(rows.length - 1, i + contextLines)
      for (let j = start; j <= end; j++) {
        visible[j] = true
      }
    }
  }

  if (!anyChange) {
    return rows.map((row) => ({ type: 'row', row }))
  }

  const out: CollapsedDisplayItem[] = []
  let i = 0
  while (i < rows.length) {
    if (visible[i]) {
      out.push({ type: 'row', row: rows[i] })
      i++
    } else {
      const start = i
      while (i < rows.length && !visible[i]) {
        i++
      }
      const hiddenCount = i - start
      if (hiddenCount <= 1) {
        out.push({ type: 'row', row: rows[start] })
      } else {
        out.push({
          type: 'gap',
          id: `gap-${start}-${i - 1}`,
          hiddenCount,
          startRowIndex: start,
          endRowIndex: i - 1
        })
      }
    }
  }
  return out
}

export function formatUnifiedDiff(rows: SideBySideDiffRow[], leftLabel = '原始 (A)', rightLabel = '目标 (B)'): string {
  const out: string[] = [`--- ${leftLabel}`, `+++ ${rightLabel}`]
  for (const r of rows) {
    if (r.kind === 'equal') {
      out.push(` ${r.leftText}`)
    } else if (r.kind === 'delete') {
      out.push(`-${r.leftText}`)
    } else if (r.kind === 'insert') {
      out.push(`+${r.rightText}`)
    } else {
      out.push(`-${r.leftText}`)
      out.push(`+${r.rightText}`)
    }
  }
  return out.join('\n')
}
