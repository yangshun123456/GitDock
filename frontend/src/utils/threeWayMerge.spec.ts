import { describe, expect, it } from 'vitest'
import {
  acceptRegionSide,
  applyCenterPatchToLines,
  computeThreeWayModel,
  ignoreRegionSide,
  isRegionResolved
} from './threeWayMerge'

describe('threeWayMerge (WebStorm 3-way model)', () => {
  it('models same-point insertion conflict with clean Base in center and supports sequential accept (left then right)', () => {
    const base = ['function positions(){', '  if(settings.count===1)return [[50,-1]];', '}'].join('\n') + '\n'
    const ours =
      ['function positions(){', '  console.log(1121)', '  if(settings.count===1)return [[50,-1]];', '}'].join('\n') +
      '\n'
    const theirs =
      ['function positions(){', '  console.log(123123)', '  if(settings.count===1)return [[50,-1]];', '}'].join('\n') +
      '\n'

    const model = computeThreeWayModel(base, ours, theirs)
    expect(model.regions).toHaveLength(1)

    const r = model.regions[0]
    expect(r.kind).toBe('conflict')
    expect(r.oursStart).toBe(1)
    expect(r.oursEnd).toBe(2)
    expect(r.theirsStart).toBe(1)
    expect(r.theirsEnd).toBe(2)
    // Center starts cleanly from Base (0 lines at insertion point, no <<<<<<< markers)
    expect(r.centerStart).toBe(1)
    expect(r.centerEnd).toBe(1)
    expect(model.initialCenterLines).toEqual(['function positions(){', '  if(settings.count===1)return [[50,-1]];', '}'])

    // Click » on Left -> inserts console.log(1121), Right still pending
    let center = model.initialCenterLines.slice()
    const p1 = acceptRegionSide(model.regions, r.id, 'left')!
    center = applyCenterPatchToLines(center, p1)
    expect(center).toEqual([
      'function positions(){',
      '  console.log(1121)',
      '  if(settings.count===1)return [[50,-1]];',
      '}'
    ])
    expect(r.leftState).toBe('accepted')
    expect(r.rightState).toBe('pending')
    expect(isRegionResolved(r)).toBe(false)

    // Click « on Right -> appends console.log(123123) right after Left's line!
    const p2 = acceptRegionSide(model.regions, r.id, 'right')!
    center = applyCenterPatchToLines(center, p2)
    expect(center).toEqual([
      'function positions(){',
      '  console.log(1121)',
      '  console.log(123123)',
      '  if(settings.count===1)return [[50,-1]];',
      '}'
    ])
    expect(isRegionResolved(r)).toBe(true)
  })

  it('separates non-conflicting ours/theirs edits from conflicts and shifts downstream center ranges', () => {
    const base = ['a', 'b', 'c', 'd', 'e'].join('\n') + '\n'
    const ours = ['a-ours', 'a-ours-2', 'b', 'c-ours', 'd', 'e'].join('\n') + '\n'
    const theirs = ['a', 'b', 'c-theirs', 'd', 'e-theirs'].join('\n') + '\n'

    const model = computeThreeWayModel(base, ours, theirs)
    expect(model.regions.map((r) => r.kind)).toEqual(['ours_change', 'conflict', 'theirs_change'])

    let center = model.initialCenterLines.slice()
    // Accept non-conflicting left change (grows center by +1 line)
    const pLeft = acceptRegionSide(model.regions, model.regions[0].id, 'left')!
    center = applyCenterPatchToLines(center, pLeft)
    expect(isRegionResolved(model.regions[0])).toBe(true)
    // Conflict region centerStart shifted from 2 -> 3
    expect(model.regions[1].centerStart).toBe(3)
    expect(model.regions[1].centerEnd).toBe(4)

    // Accept non-conflicting right change
    const pRight = acceptRegionSide(model.regions, model.regions[2].id, 'right')!
    center = applyCenterPatchToLines(center, pRight)
    expect(isRegionResolved(model.regions[2])).toBe(true)

    // On conflict: ignore left, accept right
    expect(ignoreRegionSide(model.regions, model.regions[1].id, 'left')).toBe(true)
    const pConflict = acceptRegionSide(model.regions, model.regions[1].id, 'right')!
    center = applyCenterPatchToLines(center, pConflict)
    expect(isRegionResolved(model.regions[1])).toBe(true)
    expect(center).toEqual(['a-ours', 'a-ours-2', 'b', 'c-theirs', 'd', 'e-theirs'])
  })

  it('auto-applies identical changes made on both sides without creating a conflict', () => {
    const base = 'line1\nold\nline3\n'
    const ours = 'line1\nsame-fix\nline3\n'
    const theirs = 'line1\nsame-fix\nline3\n'

    const model = computeThreeWayModel(base, ours, theirs)
    expect(model.regions).toHaveLength(0)
    expect(model.initialCenterLines).toEqual(['line1', 'same-fix', 'line3'])
  })
})
