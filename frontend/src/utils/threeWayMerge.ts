import { parseConflictContent } from './conflictParser'

export type MergeRegionKind = 'ours_change' | 'theirs_change' | 'conflict'
export type SideActionState = 'pending' | 'accepted' | 'ignored'

export interface MergeRegion {
  id: number
  kind: MergeRegionKind
  baseStart: number
  baseEnd: number
  baseLines: string[]
  oursStart: number
  oursEnd: number
  oursLines: string[]
  theirsStart: number
  theirsEnd: number
  theirsLines: string[]
  centerStart: number
  centerEnd: number
  leftState: SideActionState
  rightState: SideActionState
  appliedSides: Array<'left' | 'right'>
}

export interface ThreeWayModel {
  eol: '\r\n' | '\n'
  hasTrailingNewline: boolean
  oursLines: string[]
  theirsLines: string[]
  initialCenterLines: string[]
  regions: MergeRegion[]
}

export interface LineEdit {
  aStart: number
  aEnd: number
  bStart: number
  bEnd: number
}

export interface CenterPatch {
  fromLine: number
  toLine: number
  insertLines: string[]
}

function splitLinesMeta(text: string): { lines: string[]; eol: '\r\n' | '\n'; hasTrailingNewline: boolean } {
  const eol: '\r\n' | '\n' = text.includes('\r\n') ? '\r\n' : '\n'
  const norm = text.replace(/\r\n/g, '\n')
  const hasTrailingNewline = norm.endsWith('\n')
  const stripped = hasTrailingNewline ? norm.slice(0, -1) : norm
  const lines = stripped === '' && !hasTrailingNewline ? [] : stripped.split('\n')
  return { lines, eol, hasTrailingNewline }
}

export function joinLinesWithMeta(lines: string[], eol: '\r\n' | '\n', hasTrailingNewline: boolean): string {
  const joined = lines.join(eol)
  if (hasTrailingNewline && lines.length > 0) {
    return joined + eol
  }
  return joined
}

function arraysEqual(a: string[], b: string[]): boolean {
  if (a.length !== b.length) return false
  for (let i = 0; i < a.length; i++) {
    if (a[i] !== b[i]) return false
  }
  return true
}

/**
 * Myers O(ND) shortest edit script line diff.
 * Trims common prefix/suffix first and caps maxD to keep worst-case latency bounded.
 */
export function computeLineEdits(a: string[], b: string[]): LineEdit[] {
  let prefix = 0
  const minLen = Math.min(a.length, b.length)
  while (prefix < minLen && a[prefix] === b[prefix]) {
    prefix++
  }

  let aEndTrim = a.length
  let bEndTrim = b.length
  while (aEndTrim > prefix && bEndTrim > prefix && a[aEndTrim - 1] === b[bEndTrim - 1]) {
    aEndTrim--
    bEndTrim--
  }

  const aSlice = a.slice(prefix, aEndTrim)
  const bSlice = b.slice(prefix, bEndTrim)
  const n = aSlice.length
  const m = bSlice.length

  if (n === 0 && m === 0) return []
  if (n === 0 || m === 0) {
    return [{ aStart: prefix, aEnd: aEndTrim, bStart: prefix, bEnd: bEndTrim }]
  }

  const maxD = Math.min(n + m, 1500)
  const offset = maxD
  let v = new Int32Array(2 * maxD + 1)
  const trace: Int32Array[] = []
  let foundD = -1

  for (let d = 0; d <= maxD; d++) {
    trace.push(v.slice())
    for (let k = -d; k <= d; k += 2) {
      let x: number
      if (k === -d || (k !== d && v[k - 1 + offset] < v[k + 1 + offset])) {
        x = v[k + 1 + offset]
      } else {
        x = v[k - 1 + offset] + 1
      }
      let y = x - k
      while (x < n && y < m && aSlice[x] === bSlice[y]) {
        x++
        y++
      }
      v[k + offset] = x
      if (x >= n && y >= m) {
        foundD = d
        break
      }
    }
    if (foundD >= 0) break
  }

  if (foundD < 0) {
    return [{ aStart: prefix, aEnd: aEndTrim, bStart: prefix, bEnd: bEndTrim }]
  }

  // Backtrack edit operations: 'eq' | 'del' | 'ins'
  const ops: Array<'eq' | 'del' | 'ins'> = []
  let x = n
  let y = m
  for (let d = foundD; d > 0; d--) {
    const prevV = trace[d]
    const k = x - y
    let prevK: number
    if (k === -d || (k !== d && prevV[k - 1 + offset] < prevV[k + 1 + offset])) {
      prevK = k + 1
    } else {
      prevK = k - 1
    }
    const prevX = prevV[prevK + offset]
    const prevY = prevX - prevK

    while (x > prevX && y > prevY) {
      ops.push('eq')
      x--
      y--
    }
    if (x === prevX) {
      ops.push('ins')
      y--
    } else {
      ops.push('del')
      x--
    }
  }
  while (x > 0 && y > 0) {
    ops.push('eq')
    x--
    y--
  }
  ops.reverse()

  // Group contiguous non-equal operations into LineEdits
  const edits: LineEdit[] = []
  let ai = prefix
  let bi = prefix
  let cur: LineEdit | null = null

  for (const op of ops) {
    if (op === 'eq') {
      if (cur) {
        edits.push(cur)
        cur = null
      }
      ai++
      bi++
    } else if (op === 'del') {
      if (!cur) cur = { aStart: ai, aEnd: ai, bStart: bi, bEnd: bi }
      ai++
      cur.aEnd = ai
    } else {
      if (!cur) cur = { aStart: ai, aEnd: ai, bStart: bi, bEnd: bi }
      bi++
      cur.bEnd = bi
    }
  }
  if (cur) edits.push(cur)

  return edits
}

/**
 * Builds a WebStorm-style 3-way merge model where Center starts from Base
 * (with identical both-side edits auto-applied) and non-conflicting / conflicting
 * regions track Left (Ours) and Right (Theirs) independently.
 */
export function computeThreeWayModel(
  baseText: string,
  oursText: string,
  theirsText: string,
  workText = ''
): ThreeWayModel {
  const oursMeta = splitLinesMeta(oursText)
  const theirsMeta = splitLinesMeta(theirsText)
  const baseMeta = splitLinesMeta(baseText)

  // Fallback for AA (add/add) conflicts where Git stage :1: base is absent
  if (baseText === '' && workText.includes('<<<<<<<')) {
    return buildModelFromMarkers(workText, oursMeta.eol, oursMeta.hasTrailingNewline)
  }

  const baseLines = baseMeta.lines
  const oursLines = oursMeta.lines
  const theirsLines = theirsMeta.lines

  const oursEdits = computeLineEdits(baseLines, oursLines)
  const theirsEdits = computeLineEdits(baseLines, theirsLines)

  const regions: MergeRegion[] = []
  const initialCenterLines: string[] = []

  let oi = 0
  let ti = 0
  let basePos = 0
  let oursOffset = 0
  let theirsOffset = 0
  let nextId = 1

  while (oi < oursEdits.length || ti < theirsEdits.length) {
    const nextOurs = oi < oursEdits.length ? oursEdits[oi] : null
    const nextTheirs = ti < theirsEdits.length ? theirsEdits[ti] : null

    let clusterBaseStart: number
    if (nextOurs && (!nextTheirs || nextOurs.aStart <= nextTheirs.aStart)) {
      clusterBaseStart = nextOurs.aStart
    } else {
      clusterBaseStart = nextTheirs!.aStart
    }

    // Copy untouched equal lines before this cluster
    if (clusterBaseStart > basePos) {
      for (let k = basePos; k < clusterBaseStart; k++) {
        initialCenterLines.push(baseLines[k])
      }
      basePos = clusterBaseStart
    }

    // Collect all overlapping or touching edits from both sides into one cluster
    let clusterBaseEnd = clusterBaseStart
    let hasOurs = false
    let hasTheirs = false
    let oStart = clusterBaseStart + oursOffset
    let oEnd = oStart
    let tStart = clusterBaseStart + theirsOffset
    let tEnd = tStart

    let expanded = true
    while (expanded) {
      expanded = false
      while (oi < oursEdits.length && oursEdits[oi].aStart <= clusterBaseEnd) {
        const e = oursEdits[oi]
        if (!hasOurs) {
          oStart = e.bStart
          hasOurs = true
        }
        if (e.aEnd > clusterBaseEnd) clusterBaseEnd = e.aEnd
        oEnd = e.bEnd
        oursOffset = e.bEnd - e.aEnd
        oi++
        expanded = true
      }
      while (ti < theirsEdits.length && theirsEdits[ti].aStart <= clusterBaseEnd) {
        const e = theirsEdits[ti]
        if (!hasTheirs) {
          tStart = e.bStart
          hasTheirs = true
        }
        if (e.aEnd > clusterBaseEnd) clusterBaseEnd = e.aEnd
        tEnd = e.bEnd
        theirsOffset = e.bEnd - e.aEnd
        ti++
        expanded = true
      }
    }

    // Align side start/end with exact clusterBaseStart..clusterBaseEnd
    const oursClusterStart = hasOurs ? Math.min(oStart, clusterBaseStart + (oStart - clusterBaseStart)) : clusterBaseStart + oursOffset
    const oursClusterEnd = clusterBaseEnd + oursOffset
    const theirsClusterStart = hasTheirs ? Math.min(tStart, clusterBaseStart + (tStart - clusterBaseStart)) : clusterBaseStart + theirsOffset
    const theirsClusterEnd = clusterBaseEnd + theirsOffset

    // Recompute exact side start using offset before the cluster
    const prevOursOffset = oursClusterEnd - clusterBaseEnd - (hasOurs ? (oEnd - oStart) - (clusterBaseEnd - clusterBaseStart) : 0)
    void prevOursOffset

    const finalOursStart = clusterBaseStart + (hasOurs ? oursEdits[oi - 1].bStart - oursEdits[oi - 1].aStart : oursOffset)
    const exactOursStart = computeClusterSideStart(oursEdits, oi, clusterBaseStart, oursOffset, hasOurs)
    const exactTheirsStart = computeClusterSideStart(theirsEdits, ti, clusterBaseStart, theirsOffset, hasTheirs)
    void finalOursStart
    void oursClusterStart
    void theirsClusterStart

    const baseSlice = baseLines.slice(clusterBaseStart, clusterBaseEnd)
    const oursSlice = oursLines.slice(exactOursStart, oursClusterEnd)
    const theirsSlice = theirsLines.slice(exactTheirsStart, theirsClusterEnd)

    const oursChanged = !arraysEqual(baseSlice, oursSlice)
    const theirsChanged = !arraysEqual(baseSlice, theirsSlice)

    if (!oursChanged && !theirsChanged) {
      initialCenterLines.push(...baseSlice)
    } else if (oursChanged && theirsChanged && arraysEqual(oursSlice, theirsSlice)) {
      // Both sides made the identical change -> auto-apply into Center without prompting
      initialCenterLines.push(...oursSlice)
    } else {
      let kind: MergeRegionKind
      let leftState: SideActionState = 'pending'
      let rightState: SideActionState = 'pending'
      if (oursChanged && theirsChanged) {
        kind = 'conflict'
      } else if (oursChanged) {
        kind = 'ours_change'
        rightState = 'ignored'
      } else {
        kind = 'theirs_change'
        leftState = 'ignored'
      }

      const centerStart = initialCenterLines.length
      initialCenterLines.push(...baseSlice)
      const centerEnd = initialCenterLines.length

      regions.push({
        id: nextId++,
        kind,
        baseStart: clusterBaseStart,
        baseEnd: clusterBaseEnd,
        baseLines: baseSlice,
        oursStart: exactOursStart,
        oursEnd: oursClusterEnd,
        oursLines: oursSlice,
        theirsStart: exactTheirsStart,
        theirsEnd: theirsClusterEnd,
        theirsLines: theirsSlice,
        centerStart,
        centerEnd,
        leftState,
        rightState,
        appliedSides: []
      })
    }

    basePos = clusterBaseEnd
  }

  // Copy trailing untouched lines
  if (basePos < baseLines.length) {
    for (let k = basePos; k < baseLines.length; k++) {
      initialCenterLines.push(baseLines[k])
    }
  }

  return {
    eol: oursMeta.eol,
    hasTrailingNewline: oursMeta.hasTrailingNewline || theirsMeta.hasTrailingNewline || baseMeta.hasTrailingNewline,
    oursLines,
    theirsLines,
    initialCenterLines,
    regions
  }
}

function computeClusterSideStart(
  edits: LineEdit[],
  nextIdx: number,
  clusterBaseStart: number,
  currentOffset: number,
  hasEditsInCluster: boolean
): number {
  if (!hasEditsInCluster) {
    return clusterBaseStart + currentOffset
  }
  // Find the first edit that belonged to this cluster
  let firstInCluster = nextIdx - 1
  while (firstInCluster > 0 && edits[firstInCluster - 1].aStart >= clusterBaseStart) {
    firstInCluster--
  }
  const firstEdit = edits[firstInCluster]
  const offsetBeforeCluster = firstEdit.bStart - firstEdit.aStart
  return clusterBaseStart + offsetBeforeCluster
}

function buildModelFromMarkers(workText: string, eol: '\r\n' | '\n', hasTrailingNewline: boolean): ThreeWayModel {
  const parsed = parseConflictContent(workText)
  const oursLines: string[] = []
  const theirsLines: string[] = []
  const initialCenterLines: string[] = []
  const regions: MergeRegion[] = []
  let nextId = 1

  for (const seg of parsed.segments) {
    if (seg.type === 'common') {
      oursLines.push(...seg.lines)
      theirsLines.push(...seg.lines)
      initialCenterLines.push(...seg.lines)
    } else {
      const oursStart = oursLines.length
      oursLines.push(...seg.oursLines)
      const oursEnd = oursLines.length

      const theirsStart = theirsLines.length
      theirsLines.push(...seg.theirsLines)
      const theirsEnd = theirsLines.length

      const centerStart = initialCenterLines.length
      initialCenterLines.push(...seg.baseLines)
      const centerEnd = initialCenterLines.length

      regions.push({
        id: nextId++,
        kind: 'conflict',
        baseStart: centerStart,
        baseEnd: centerEnd,
        baseLines: seg.baseLines,
        oursStart,
        oursEnd,
        oursLines: seg.oursLines,
        theirsStart,
        theirsEnd,
        theirsLines: seg.theirsLines,
        centerStart,
        centerEnd,
        leftState: 'pending',
        rightState: 'pending',
        appliedSides: []
      })
    }
  }

  return {
    eol,
    hasTrailingNewline,
    oursLines,
    theirsLines,
    initialCenterLines,
    regions
  }
}

export function isRegionResolved(r: MergeRegion): boolean {
  return r.leftState !== 'pending' && r.rightState !== 'pending'
}

/**
 * Applies a Left ('ours') or Right ('theirs') accept action to a region, mutating
 * region center ranges and returning the exact CenterPatch to dispatch to the editor.
 */
export function acceptRegionSide(regions: MergeRegion[], regionId: number, side: 'left' | 'right'): CenterPatch | null {
  const idx = regions.findIndex((r) => r.id === regionId)
  if (idx < 0) return null
  const r = regions[idx]

  if (side === 'left' && r.leftState !== 'pending') return null
  if (side === 'right' && r.rightState !== 'pending') return null

  const insertLines = side === 'left' ? r.oursLines : r.theirsLines
  let patch: CenterPatch
  let lineDelta: number

  if (r.appliedSides.length === 0) {
    // First side applied replaces the base slice in Center
    patch = {
      fromLine: r.centerStart,
      toLine: r.centerEnd,
      insertLines
    }
    lineDelta = insertLines.length - (r.centerEnd - r.centerStart)
    r.centerEnd = r.centerStart + insertLines.length
  } else {
    // Second side applied appends right after the already-applied side
    patch = {
      fromLine: r.centerEnd,
      toLine: r.centerEnd,
      insertLines
    }
    lineDelta = insertLines.length
    r.centerEnd += insertLines.length
  }

  r.appliedSides.push(side)
  if (side === 'left') r.leftState = 'accepted'
  else r.rightState = 'accepted'

  if (lineDelta !== 0) {
    for (let i = idx + 1; i < regions.length; i++) {
      regions[i].centerStart += lineDelta
      regions[i].centerEnd += lineDelta
    }
  }

  return patch
}

export function ignoreRegionSide(regions: MergeRegion[], regionId: number, side: 'left' | 'right'): boolean {
  const r = regions.find((item) => item.id === regionId)
  if (!r) return false
  if (side === 'left') {
    if (r.leftState !== 'pending') return false
    r.leftState = 'ignored'
    return true
  }
  if (r.rightState !== 'pending') return false
  r.rightState = 'ignored'
  return true
}

/**
 * Applies a CenterPatch to a plain string[] array (used for tests and batch operations).
 */
export function applyCenterPatchToLines(lines: string[], patch: CenterPatch): string[] {
  const next = lines.slice()
  next.splice(patch.fromLine, patch.toLine - patch.fromLine, ...patch.insertLines)
  return next
}

/**
 * Adjusts tracked region center ranges when the user manually inserts or deletes lines in Center.
 */
export function adjustRegionsForLineDelta(
  regions: MergeRegion[],
  editFromLine: number,
  oldEndLine: number,
  newEndLine: number
): void {
  const delta = newEndLine - oldEndLine
  if (delta === 0) return

  for (const r of regions) {
    if (oldEndLine <= r.centerStart) {
      r.centerStart = Math.max(0, r.centerStart + delta)
      r.centerEnd = Math.max(r.centerStart, r.centerEnd + delta)
    } else if (editFromLine < r.centerEnd) {
      r.centerEnd = Math.max(r.centerStart, r.centerEnd + delta)
    }
  }
}
