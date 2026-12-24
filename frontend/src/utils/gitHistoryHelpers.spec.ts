import { describe, expect, it } from 'vitest'
import {
  buildBlameLineMap,
  formatBlameDate,
  formatCommitDateTime,
  pickBlameAccentColor,
  resolveSelectionLineRange
} from './gitHistoryHelpers'
import type { BlameLine } from '../api/wails'

function makeMockDoc(lines: string[]) {
  const offsets: number[] = []
  let pos = 0
  for (const line of lines) {
    offsets.push(pos)
    pos += line.length + 1
  }
  return {
    lineAt(p: number) {
      for (let i = offsets.length - 1; i >= 0; i--) {
        if (p >= offsets[i]) {
          return { number: i + 1, from: offsets[i] }
        }
      }
      return { number: 1, from: 0 }
    }
  }
}

describe('gitHistoryHelpers', () => {
  it('resolves selection line ranges accurately including trailing newline boundary', () => {
    // 4 lines:
    // L1: "aaa" (0..3)
    // L2: "bbb" (4..7)
    // L3: "ccc" (8..11)
    // L4: "ddd" (12..15)
    const doc = makeMockDoc(['aaa', 'bbb', 'ccc', 'ddd'])

    expect(resolveSelectionLineRange(doc, 2, 2)).toBeNull()
    expect(resolveSelectionLineRange(doc, 0, 3)).toEqual({ startLine: 1, endLine: 1 })
    // Selection ending right at start of line 3 (offset 8) should cover lines 1..2, not 1..3
    expect(resolveSelectionLineRange(doc, 0, 8)).toEqual({ startLine: 1, endLine: 2 })
    // Selection reaching into line 3 (offset 10) covers lines 1..3
    expect(resolveSelectionLineRange(doc, 4, 10)).toEqual({ startLine: 2, endLine: 3 })
    // Reversed anchor/head works identically
    expect(resolveSelectionLineRange(doc, 10, 4)).toEqual({ startLine: 2, endLine: 3 })
  })

  it('formats blame dates and full date-times consistently', () => {
    const ts = Math.floor(new Date(2026, 11, 22, 9, 5, 0).getTime() / 1000)
    expect(formatBlameDate(ts)).toBe('2026/12/22')
    expect(formatCommitDateTime(ts)).toBe('2026-12-22 09:05')
    expect(formatBlameDate(0)).toBe('')
    expect(formatCommitDateTime(0)).toBe('')
  })

  it('assigns deterministic accent colors and detects consecutive same-commit rows', () => {
    const c1 = pickBlameAccentColor('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', false)
    const c1Again = pickBlameAccentColor('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', false)
    const uncommitted = pickBlameAccentColor('0000000000000000000000000000000000000000', true)
    expect(c1).toBe(c1Again)
    expect(c1).not.toBe('')
    expect(uncommitted).not.toBe('')

    const rows: BlameLine[] = [
      {
        line: 1,
        hash: 'aaa',
        shortHash: 'aaa',
        author: 'Alice',
        email: 'a@x',
        timestamp: 1700000000,
        summary: 'init',
        originalLine: 1,
        filename: 'a.ts',
        isUncommitted: false
      },
      {
        line: 2,
        hash: 'aaa',
        shortHash: 'aaa',
        author: 'Alice',
        email: 'a@x',
        timestamp: 1700000000,
        summary: 'init',
        originalLine: 2,
        filename: 'a.ts',
        isUncommitted: false
      },
      {
        line: 3,
        hash: 'bbb',
        shortHash: 'bbb',
        author: 'Bob',
        email: 'b@x',
        timestamp: 1700001000,
        summary: 'fix',
        originalLine: 3,
        filename: 'a.ts',
        isUncommitted: false
      }
    ]
    const map = buildBlameLineMap(rows)
    expect(map.get(1)?.sameAsPrev).toBe(false)
    expect(map.get(2)?.sameAsPrev).toBe(true)
    expect(map.get(3)?.sameAsPrev).toBe(false)
  })
})
