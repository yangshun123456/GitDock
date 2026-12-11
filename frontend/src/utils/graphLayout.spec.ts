import { describe, expect, it } from 'vitest'
import { layoutCommitGraph } from './graphLayout'
import type { CommitNode } from '../api/wails'

function makeCommit(hash: string, parents: string[]): CommitNode {
  return {
    hash,
    shortHash: hash.slice(0, 7),
    parents,
    author: 'Tester',
    email: 't@example.com',
    timestamp: 1700000000,
    relativeTime: '1m ago',
    subject: hash,
    body: '',
    refs: []
  }
}

describe('layoutCommitGraph', () => {
  it('keeps linear history on lane 0', () => {
    const rows = layoutCommitGraph([
      makeCommit('c3', ['c2']),
      makeCommit('c2', ['c1']),
      makeCommit('c1', [])
    ])
    expect(rows.map((r) => r.lane)).toEqual([0, 0, 0])
    expect(rows[0].edges).toEqual([{ fromLane: 0, toLane: 0, colorIndex: 0, isMerge: false }])
    expect(rows[2].edges).toEqual([])
  })

  it('allocates a branch lane on merge and recycles it once merged back', () => {
    // c4 (merge c3 + f1) -> c3 (c1) -> f1 (c1) -> c1 -> c0
    const rows = layoutCommitGraph([
      makeCommit('c4', ['c3', 'f1']),
      makeCommit('c3', ['c1']),
      makeCommit('f1', ['c1']),
      makeCommit('c1', ['c0']),
      makeCommit('c0', [])
    ])

    expect(rows[0].lane).toBe(0)
    // merge commit c4 has edges to c3 (lane 0) and f1 (lane 1)
    expect(rows[0].edges.some((e) => e.fromLane === 0 && e.toLane === 1 && e.isMerge)).toBe(true)
    expect(rows[1].lane).toBe(0)
    expect(rows[2].lane).toBe(1)
    // c1 merges both back to lane 0, lane 1 is freed!
    expect(rows[3].lane).toBe(0)
    expect(rows[3].activeLanes).toEqual([0])
    expect(rows[4].lane).toBe(0)
  })
})
