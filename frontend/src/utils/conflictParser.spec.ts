import { describe, expect, it } from 'vitest'
import { buildMergedContent, countUnresolvedMarkers, parseConflictContent } from './conflictParser'

describe('conflictParser', () => {
  it('parses standard 2-way conflict blocks and rebuilds chosen sides cleanly', () => {
    const raw = [
      'const a = 1',
      '<<<<<<< HEAD',
      'const b = "ours"',
      '=======',
      'const b = "theirs"',
      '>>>>>>> feat/login',
      'const c = 3',
      ''
    ].join('\n')

    const parsed = parseConflictContent(raw)
    expect(parsed.conflictCount).toBe(1)
    expect(parsed.segments).toHaveLength(3)
    expect(buildMergedContent(parsed)).toBe(raw)
    expect(countUnresolvedMarkers(raw)).toBe(1)

    const block = parsed.segments[1]
    if (block.type !== 'conflict') throw new Error('expected conflict segment')
    expect(block.oursLabel).toBe('HEAD')
    expect(block.theirsLabel).toBe('feat/login')

    block.choice = 'ours'
    expect(buildMergedContent(parsed)).toBe('const a = 1\nconst b = "ours"\nconst c = 3\n')
    expect(countUnresolvedMarkers(buildMergedContent(parsed))).toBe(0)

    block.choice = 'theirs'
    expect(buildMergedContent(parsed)).toBe('const a = 1\nconst b = "theirs"\nconst c = 3\n')

    block.choice = 'both_ours_first'
    expect(buildMergedContent(parsed)).toBe('const a = 1\nconst b = "ours"\nconst b = "theirs"\nconst c = 3\n')

    block.choice = 'both_theirs_first'
    expect(buildMergedContent(parsed)).toBe('const a = 1\nconst b = "theirs"\nconst b = "ours"\nconst c = 3\n')
  })

  it('supports diff3 base markers and preserves CRLF line endings', () => {
    const raw = [
      'header',
      '<<<<<<< HEAD',
      'ours-line',
      '||||||| base',
      'base-line',
      '=======',
      'theirs-line',
      '>>>>>>> feat/x',
      'footer',
      ''
    ].join('\r\n')

    const parsed = parseConflictContent(raw)
    expect(parsed.eol).toBe('\r\n')
    expect(parsed.conflictCount).toBe(1)
    const block = parsed.segments[1]
    if (block.type !== 'conflict') throw new Error('expected conflict segment')
    expect(block.baseLines).toEqual(['base-line'])
    block.choice = 'theirs'
    expect(buildMergedContent(parsed)).toBe('header\r\ntheirs-line\r\nfooter\r\n')
  })

  it('does not falsely flag markdown headings (=======) as conflict markers', () => {
    const md = 'Title\n=======\nBody text\n'
    expect(countUnresolvedMarkers(md)).toBe(0)
  })
})
