import type { CommitNode } from '../api/wails'

export interface GraphEdge {
  fromLane: number
  toLane: number
  colorIndex: number
  isMerge: boolean
}

export interface GraphRowLayout {
  commit: CommitNode
  lane: number
  colorIndex: number
  incomingLanes: Array<{ lane: number; colorIndex: number }>
  passingLanes: Array<{ lane: number; colorIndex: number }>
  activeLanes: number[]
  edges: GraphEdge[]
}

export const LANE_COLORS = [
  '#3fb6c6', // teal (main)
  '#4c8bf5', // cobalt blue
  '#b15ce6', // purple
  '#e2a43b', // amber
  '#38a169', // green
  '#ec4899'  // magenta
]

export const LANE_RIBBONS = [
  'rgba(63, 182, 198, 0.18)',
  'rgba(76, 139, 245, 0.18)',
  'rgba(177, 92, 230, 0.18)',
  'rgba(226, 164, 59, 0.16)',
  'rgba(56, 161, 105, 0.18)',
  'rgba(236, 72, 153, 0.16)'
]

export function layoutCommitGraph(commits: CommitNode[]): GraphRowLayout[] {
  const lanes: Array<string | null> = []
  const laneColors: number[] = []
  let nextColor = 0

  const allocFreeLane = (preferredColor?: number): { slot: number; color: number } => {
    const freeIdx = lanes.findIndex((x) => x === null)
    if (freeIdx >= 0) {
      const col = preferredColor ?? (nextColor++ % LANE_COLORS.length)
      laneColors[freeIdx] = col
      return { slot: freeIdx, color: col }
    }
    const slot = lanes.length
    const col = preferredColor ?? (nextColor++ % LANE_COLORS.length)
    lanes.push(null)
    laneColors.push(col)
    return { slot, color: col }
  }

  const trimTrailingNulls = () => {
    while (lanes.length > 0 && lanes[lanes.length - 1] === null) {
      lanes.pop()
      laneColors.pop()
    }
  }

  const rows: GraphRowLayout[] = []

  for (const commit of commits) {
    // Snapshot incoming active lanes before consuming this commit
    const incomingLanes: Array<{ lane: number; colorIndex: number }> = []
    for (let i = 0; i < lanes.length; i++) {
      if (lanes[i] !== null) {
        incomingLanes.push({ lane: i, colorIndex: laneColors[i] })
      }
    }

    let lane = lanes.findIndex((h) => h === commit.hash)
    let colorIndex = 0
    if (lane >= 0) {
      colorIndex = laneColors[lane]
    } else {
      const alloc = allocFreeLane()
      lane = alloc.slot
      colorIndex = alloc.color
    }

    // Consume all references to commit.hash on active lanes (if multiple lanes converged here)
    lanes[lane] = null
    for (let i = 0; i < lanes.length; i++) {
      if (lanes[i] === commit.hash) {
        lanes[i] = null
      }
    }

    const passingLanes: Array<{ lane: number; colorIndex: number }> = []
    for (let i = 0; i < lanes.length; i++) {
      if (i !== lane && lanes[i] !== null) {
        passingLanes.push({ lane: i, colorIndex: laneColors[i] })
      }
    }

    const edges: GraphEdge[] = []
    const parents = commit.parents || []
    parents.forEach((pHash, pIdx) => {
      const existing = lanes.findIndex((h) => h === pHash)
      if (pIdx === 0) {
        if (existing >= 0) {
          edges.push({ fromLane: lane, toLane: existing, colorIndex, isMerge: false })
        } else {
          lanes[lane] = pHash
          laneColors[lane] = colorIndex
          edges.push({ fromLane: lane, toLane: lane, colorIndex, isMerge: false })
        }
      } else {
        if (existing >= 0) {
          edges.push({ fromLane: lane, toLane: existing, colorIndex: laneColors[existing], isMerge: true })
        } else {
          const alloc = allocFreeLane()
          lanes[alloc.slot] = pHash
          edges.push({ fromLane: lane, toLane: alloc.slot, colorIndex: alloc.color, isMerge: true })
        }
      }
    })

    trimTrailingNulls()

    const activeLanes: number[] = []
    for (let i = 0; i < lanes.length; i++) {
      if (lanes[i] !== null) {
        activeLanes.push(i)
      }
    }

    rows.push({
      commit,
      lane,
      colorIndex,
      incomingLanes,
      passingLanes,
      activeLanes,
      edges
    })
  }

  return rows
}
