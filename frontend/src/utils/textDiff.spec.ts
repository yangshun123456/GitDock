import { describe, expect, it } from 'vitest'
import {
  buildSideBySideDiff,
  collapseEqualRows,
  computeInlineSegments,
  formatUnifiedDiff,
  normalizeJsonForDiff
} from './textDiff'

describe('textDiff', () => {
  it('computes side-by-side diff rows with paired modify lines and accurate stats', () => {
    const left = ['alpha', 'beta old', 'gamma', 'removed'].join('\n')
    const right = ['alpha', 'beta new', 'gamma', 'added 1', 'added 2'].join('\n')

    const res = buildSideBySideDiff(left, right)
    expect(res.identical).toBe(false)
    expect(res.stats).toEqual({
      equal: 2,
      modify: 2,
      insert: 1,
      delete: 0
    })
    expect(res.rows[0]).toMatchObject({ kind: 'equal', leftLineNo: 1, rightLineNo: 1, leftText: 'alpha', rightText: 'alpha' })
    expect(res.rows[1]).toMatchObject({ kind: 'modify', leftLineNo: 2, rightLineNo: 2, leftText: 'beta old', rightText: 'beta new' })
    expect(res.rows[4]).toMatchObject({ kind: 'insert', leftLineNo: null, rightLineNo: 5, rightText: 'added 2' })
  })

  it('computes inline character diff segments for modified lines', () => {
    const segs = computeInlineSegments('"version": "1.0.0"', '"version": "1.1.0"')
    expect(segs.left.some((s) => s.changed && s.text === '0')).toBe(true)
    expect(segs.right.some((s) => s.changed && s.text === '1')).toBe(true)
    expect(segs.left.map((s) => s.text).join('')).toBe('"version": "1.0.0"')
    expect(segs.right.map((s) => s.text).join('')).toBe('"version": "1.1.0"')
  })

  it('supports ignoreWhitespace and ignoreCase comparison options', () => {
    const res = buildSideBySideDiff('  Hello World  \nfoo', 'hello world\nFOO', {
      ignoreWhitespace: true,
      ignoreCase: true
    })
    expect(res.identical).toBe(true)
    expect(res.stats.equal).toBe(2)
  })

  it('recursively sorts JSON keys for semantic diff and reports parse errors cleanly', () => {
    const a = '{"b":2,"a":{"y":true,"x":[1,{"d":4,"c":3}]}}'
    const b = '{"a":{"x":[1,{"c":3,"d":4}],"y":true},"b":2}'
    const normA = normalizeJsonForDiff(a, true)
    const normB = normalizeJsonForDiff(b, true)
    expect(normA.ok).toBe(true)
    expect(normB.ok).toBe(true)
    expect(normA.text).toBe(normB.text)

    const diff = buildSideBySideDiff(normA.text, normB.text)
    expect(diff.identical).toBe(true)

    const bad = normalizeJsonForDiff('{ bad json', true)
    expect(bad.ok).toBe(false)
    expect(bad.error).toBeTruthy()
  })

  it('collapses long unchanged runs when only-changes filter is active and formats unified diff', () => {
    const leftLines = Array.from({ length: 12 }, (_, i) => `line ${i + 1}`)
    const rightLines = [...leftLines]
    rightLines[10] = 'line 11 changed'

    const diff = buildSideBySideDiff(leftLines.join('\n'), rightLines.join('\n'))
    const display = collapseEqualRows(diff.rows, 2)
    expect(display.some((item) => item.type === 'gap' && item.hiddenCount === 8)).toBe(true)

    const patch = formatUnifiedDiff(diff.rows, 'A', 'B')
    expect(patch).toContain('--- A')
    expect(patch).toContain('+++ B')
    expect(patch).toContain('-line 11')
    expect(patch).toContain('+line 11 changed')
  })
})
