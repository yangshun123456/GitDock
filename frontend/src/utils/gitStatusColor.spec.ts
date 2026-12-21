import { describe, expect, it } from 'vitest'
import { resolveGitChangeVisual } from './gitStatusColor'

describe('gitStatusColor', () => {
  it('distinguishes added, untracked, modified, deleted, and conflicted file colors', () => {
    expect(resolveGitChangeVisual({ status: 'A', conflicted: false })).toEqual({
      color: 'var(--gk-green)',
      strikethrough: false,
      label: 'A'
    })
    expect(resolveGitChangeVisual({ status: '??', conflicted: false })).toEqual({
      color: 'var(--gk-amber)',
      strikethrough: false,
      label: '??'
    })
    expect(resolveGitChangeVisual({ status: 'M', conflicted: false })).toEqual({
      color: 'var(--gk-blue)',
      strikethrough: false,
      label: 'M'
    })
    expect(resolveGitChangeVisual({ status: 'R', conflicted: false })).toEqual({
      color: 'var(--gk-blue)',
      strikethrough: false,
      label: 'R'
    })
    expect(resolveGitChangeVisual({ status: 'D', conflicted: false })).toEqual({
      color: 'var(--gk-red)',
      strikethrough: true,
      label: 'D'
    })
    expect(resolveGitChangeVisual({ status: 'M', conflicted: true })).toEqual({
      color: 'var(--gk-red)',
      strikethrough: false,
      label: '!'
    })
    expect(resolveGitChangeVisual(null)).toBeNull()
  })
})
