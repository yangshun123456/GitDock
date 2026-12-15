/**
 * Pure TypeScript offline ISO/IEC 18004 QR Code encoder producing standalone SVG strings.
 * Supports Byte mode (UTF-8) across Versions 1–10 (EC Level M up to 213 bytes, Level L fallback up to 271 bytes).
 */

export type QrEcLevel = 'M' | 'L'

interface QrVersionSpec {
  version: number
  ecLevel: QrEcLevel
  totalCodewords: number
  ecPerBlock: number
  g1Blocks: number
  g1Data: number
  g2Blocks: number
  g2Data: number
  maxBytes: number
}

// ISO/IEC 18004 Table 9 capacities & Reed-Solomon block layouts (Versions 1..10)
const QR_SPECS: QrVersionSpec[] = [
  { version: 1, ecLevel: 'M', totalCodewords: 26, ecPerBlock: 10, g1Blocks: 1, g1Data: 16, g2Blocks: 0, g2Data: 0, maxBytes: 14 },
  { version: 2, ecLevel: 'M', totalCodewords: 44, ecPerBlock: 16, g1Blocks: 1, g1Data: 28, g2Blocks: 0, g2Data: 0, maxBytes: 26 },
  { version: 3, ecLevel: 'M', totalCodewords: 70, ecPerBlock: 26, g1Blocks: 1, g1Data: 44, g2Blocks: 0, g2Data: 0, maxBytes: 42 },
  { version: 4, ecLevel: 'M', totalCodewords: 100, ecPerBlock: 18, g1Blocks: 2, g1Data: 32, g2Blocks: 0, g2Data: 0, maxBytes: 62 },
  { version: 5, ecLevel: 'M', totalCodewords: 134, ecPerBlock: 24, g1Blocks: 2, g1Data: 43, g2Blocks: 0, g2Data: 0, maxBytes: 84 },
  { version: 6, ecLevel: 'M', totalCodewords: 172, ecPerBlock: 16, g1Blocks: 4, g1Data: 27, g2Blocks: 0, g2Data: 0, maxBytes: 106 },
  { version: 7, ecLevel: 'M', totalCodewords: 196, ecPerBlock: 18, g1Blocks: 4, g1Data: 31, g2Blocks: 0, g2Data: 0, maxBytes: 122 },
  { version: 8, ecLevel: 'M', totalCodewords: 242, ecPerBlock: 22, g1Blocks: 2, g1Data: 38, g2Blocks: 2, g2Data: 39, maxBytes: 152 },
  { version: 9, ecLevel: 'M', totalCodewords: 292, ecPerBlock: 22, g1Blocks: 3, g1Data: 36, g2Blocks: 2, g2Data: 37, maxBytes: 180 },
  { version: 10, ecLevel: 'M', totalCodewords: 346, ecPerBlock: 26, g1Blocks: 4, g1Data: 43, g2Blocks: 1, g2Data: 44, maxBytes: 213 },
  { version: 10, ecLevel: 'L', totalCodewords: 346, ecPerBlock: 18, g1Blocks: 2, g1Data: 68, g2Blocks: 2, g2Data: 69, maxBytes: 271 }
]

const ALIGNMENT_COORDS: Record<number, number[]> = {
  1: [],
  2: [6, 18],
  3: [6, 22],
  4: [6, 26],
  5: [6, 30],
  6: [6, 34],
  7: [6, 22, 38],
  8: [6, 24, 42],
  9: [6, 26, 46],
  10: [6, 28, 50]
}

const GF_EXP = new Uint8Array(512)
const GF_LOG = new Uint8Array(256)

;(() => {
  let x = 1
  for (let i = 0; i < 255; i += 1) {
    GF_EXP[i] = x
    GF_EXP[i + 255] = x
    GF_LOG[x] = i
    x <<= 1
    if (x & 0x100) {
      x ^= 0x11d
    }
  }
})()

function gfMul(a: number, b: number): number {
  if (a === 0 || b === 0) return 0
  return GF_EXP[GF_LOG[a] + GF_LOG[b]]
}

function rsGeneratorPoly(degree: number): Uint8Array {
  let poly = new Uint8Array([1])
  for (let i = 0; i < degree; i += 1) {
    const next = new Uint8Array(poly.length + 1)
    const root = GF_EXP[i]
    for (let j = 0; j < poly.length; j += 1) {
      next[j] ^= poly[j]
      next[j + 1] ^= gfMul(poly[j], root)
    }
    poly = next
  }
  return poly
}

function rsComputeEcc(data: Uint8Array, ecLen: number): Uint8Array {
  const gen = rsGeneratorPoly(ecLen)
  const buf = new Uint8Array(data.length + ecLen)
  buf.set(data)
  for (let i = 0; i < data.length; i += 1) {
    const factor = buf[i]
    if (factor === 0) continue
    for (let j = 0; j < gen.length; j += 1) {
      buf[i + j] ^= gfMul(gen[j], factor)
    }
  }
  return buf.slice(data.length)
}

function selectSpec(byteLength: number): QrVersionSpec {
  for (const spec of QR_SPECS) {
    if (byteLength <= spec.maxBytes) {
      return spec
    }
  }
  throw new Error(`QR payload too long (${byteLength} UTF-8 bytes; max supported is 271 bytes)`)
}

function encodeBytePayload(bytes: Uint8Array, spec: QrVersionSpec): Uint8Array {
  const totalDataCodewords = spec.g1Blocks * spec.g1Data + spec.g2Blocks * spec.g2Data
  const totalDataBits = totalDataCodewords * 8
  const charCountBits = spec.version >= 10 ? 16 : 8

  const bits: number[] = []
  const pushBits = (val: number, len: number) => {
    for (let i = len - 1; i >= 0; i -= 1) {
      bits.push((val >> i) & 1)
    }
  }

  // Byte mode indicator (0100) + length + payload bytes
  pushBits(0b0100, 4)
  pushBits(bytes.length, charCountBits)
  for (let i = 0; i < bytes.length; i += 1) {
    pushBits(bytes[i], 8)
  }

  // Terminator (up to 4 zero bits)
  const terminatorLen = Math.min(4, totalDataBits - bits.length)
  for (let i = 0; i < terminatorLen; i += 1) {
    bits.push(0)
  }

  // Pad to byte boundary
  while (bits.length % 8 !== 0) {
    bits.push(0)
  }

  const codewords = new Uint8Array(totalDataCodewords)
  let byteIdx = 0
  for (let i = 0; i < bits.length; i += 8) {
    let b = 0
    for (let j = 0; j < 8; j += 1) {
      b = (b << 1) | bits[i + j]
    }
    codewords[byteIdx++] = b
  }

  const padBytes = [0xec, 0x11]
  let padTurn = 0
  while (byteIdx < totalDataCodewords) {
    codewords[byteIdx++] = padBytes[padTurn % 2]
    padTurn += 1
  }

  return codewords
}

function interleaveBlocks(dataCodewords: Uint8Array, spec: QrVersionSpec): Uint8Array {
  const dataBlocks: Uint8Array[] = []
  const ecBlocks: Uint8Array[] = []

  let offset = 0
  for (let i = 0; i < spec.g1Blocks; i += 1) {
    const block = dataCodewords.slice(offset, offset + spec.g1Data)
    dataBlocks.push(block)
    ecBlocks.push(rsComputeEcc(block, spec.ecPerBlock))
    offset += spec.g1Data
  }
  for (let i = 0; i < spec.g2Blocks; i += 1) {
    const block = dataCodewords.slice(offset, offset + spec.g2Data)
    dataBlocks.push(block)
    ecBlocks.push(rsComputeEcc(block, spec.ecPerBlock))
    offset += spec.g2Data
  }

  const out = new Uint8Array(spec.totalCodewords)
  let outIdx = 0
  const maxDataLen = Math.max(spec.g1Data, spec.g2Data)

  for (let col = 0; col < maxDataLen; col += 1) {
    for (const block of dataBlocks) {
      if (col < block.length) {
        out[outIdx++] = block[col]
      }
    }
  }
  for (let col = 0; col < spec.ecPerBlock; col += 1) {
    for (const ec of ecBlocks) {
      out[outIdx++] = ec[col]
    }
  }

  return out
}

function createMatrix(size: number): boolean[][] {
  return Array.from({ length: size }, () => Array<boolean>(size).fill(false))
}

function cloneMatrix(src: boolean[][]): boolean[][] {
  return src.map((row) => row.slice())
}

function drawFinderPattern(grid: boolean[][], isFunc: boolean[][], top: number, left: number) {
  const size = grid.length
  for (let dr = -1; dr <= 7; dr += 1) {
    for (let dc = -1; dc <= 7; dc += 1) {
      const r = top + dr
      const c = left + dc
      if (r < 0 || r >= size || c < 0 || c >= size) continue
      const isDark =
        dr >= 0 &&
        dr <= 6 &&
        dc >= 0 &&
        dc <= 6 &&
        (dr === 0 || dr === 6 || dc === 0 || dc === 6 || (dr >= 2 && dr <= 4 && dc >= 2 && dc <= 4))
      grid[r][c] = isDark
      isFunc[r][c] = true
    }
  }
}

function drawAlignmentPattern(grid: boolean[][], isFunc: boolean[][], centerR: number, centerC: number) {
  for (let dr = -2; dr <= 2; dr += 1) {
    for (let dc = -2; dc <= 2; dc += 1) {
      const r = centerR + dr
      const c = centerC + dc
      const isDark = Math.abs(dr) === 2 || Math.abs(dc) === 2 || (dr === 0 && dc === 0)
      grid[r][c] = isDark
      isFunc[r][c] = true
    }
  }
}

function placeFunctionPatterns(version: number): { grid: boolean[][]; isFunc: boolean[][] } {
  const size = 21 + (version - 1) * 4
  const grid = createMatrix(size)
  const isFunc = createMatrix(size)

  // Finder patterns + 1-module separators
  drawFinderPattern(grid, isFunc, 0, 0)
  drawFinderPattern(grid, isFunc, 0, size - 7)
  drawFinderPattern(grid, isFunc, size - 7, 0)

  // Timing patterns on row 6 and col 6
  for (let i = 8; i <= size - 9; i += 1) {
    const dark = i % 2 === 0
    grid[6][i] = dark
    isFunc[6][i] = true
    grid[i][6] = dark
    isFunc[i][6] = true
  }

  // Alignment patterns for Version 2+
  const coords = ALIGNMENT_COORDS[version] || []
  for (const r of coords) {
    for (const c of coords) {
      const overlapsFinder =
        (r <= 8 && c <= 8) || (r <= 8 && c >= size - 8) || (r >= size - 8 && c <= 8)
      if (!overlapsFinder) {
        drawAlignmentPattern(grid, isFunc, r, c)
      }
    }
  }

  // Mandatory dark module
  grid[size - 8][8] = true
  isFunc[size - 8][8] = true

  // Reserve format info strips
  for (let i = 0; i <= 8; i += 1) {
    isFunc[8][i] = true
    isFunc[i][8] = true
  }
  for (let i = size - 8; i < size; i += 1) {
    isFunc[8][i] = true
  }
  for (let i = size - 7; i < size; i += 1) {
    isFunc[i][8] = true
  }

  // Version information blocks for Version 7+ (18-bit BCH(18, 6) with generator 0x1f25)
  if (version >= 7) {
    let rem = version << 12
    for (let i = 17; i >= 12; i -= 1) {
      if ((rem >> i) & 1) {
        rem ^= 0x1f25 << (i - 12)
      }
    }
    const verBits = (version << 12) | rem
    for (let k = 0; k < 18; k += 1) {
      const bit = ((verBits >> k) & 1) === 1
      const a = Math.floor(k / 3)
      const b = (k % 3) + size - 11
      grid[b][a] = bit
      isFunc[b][a] = true
      grid[a][b] = bit
      isFunc[a][b] = true
    }
  }

  return { grid, isFunc }
}

function placeDataBits(grid: boolean[][], isFunc: boolean[][], codewords: Uint8Array) {
  const size = grid.length
  const totalBits = codewords.length * 8
  let bitIdx = 0
  let rightCol = size - 1
  let upward = true

  while (rightCol >= 1) {
    if (rightCol === 6) {
      rightCol -= 1
    }
    for (let step = 0; step < size; step += 1) {
      const r = upward ? size - 1 - step : step
      for (let offset = 0; offset < 2; offset += 1) {
        const c = rightCol - offset
        if (!isFunc[r][c]) {
          let bit = false
          if (bitIdx < totalBits) {
            bit = ((codewords[bitIdx >> 3] >> (7 - (bitIdx & 7))) & 1) === 1
          }
          grid[r][c] = bit
          bitIdx += 1
        }
      }
    }
    upward = !upward
    rightCol -= 2
  }
}

function shouldMask(maskId: number, r: number, c: number): boolean {
  switch (maskId) {
    case 0:
      return (r + c) % 2 === 0
    case 1:
      return r % 2 === 0
    case 2:
      return c % 3 === 0
    case 3:
      return (r + c) % 3 === 0
    case 4:
      return (Math.floor(r / 2) + Math.floor(c / 3)) % 2 === 0
    case 5:
      return ((r * c) % 2) + ((r * c) % 3) === 0
    case 6:
      return (((r * c) % 2) + ((r * c) % 3)) % 2 === 0
    case 7:
      return (((r + c) % 2) + ((r * c) % 3)) % 2 === 0
    default:
      return false
  }
}

function writeFormatInfo(grid: boolean[][], ecLevel: QrEcLevel, maskId: number) {
  const size = grid.length
  const ecBits = ecLevel === 'L' ? 0b01 : 0b00
  const data = (ecBits << 3) | maskId
  let rem = data << 10
  for (let i = 14; i >= 10; i -= 1) {
    if ((rem >> i) & 1) {
      rem ^= 0x537 << (i - 10)
    }
  }
  const bits = ((data << 10) | rem) ^ 0x5412
  const getBit = (idx: number) => ((bits >> idx) & 1) === 1

  // Top-left strip (bit 14 -> bit 0)
  for (let i = 0; i <= 5; i += 1) {
    grid[8][i] = getBit(14 - i)
  }
  grid[8][7] = getBit(8)
  grid[8][8] = getBit(7)
  grid[7][8] = getBit(6)
  for (let i = 0; i <= 5; i += 1) {
    grid[i][8] = getBit(i)
  }

  // Bottom-left & top-right strips
  for (let i = 0; i <= 6; i += 1) {
    grid[size - 1 - i][8] = getBit(14 - i)
  }
  for (let i = 0; i <= 7; i += 1) {
    grid[8][size - 8 + i] = getBit(7 - i)
  }
}

function evaluatePenalty(grid: boolean[][]): number {
  const size = grid.length
  let penalty = 0

  const scoreLine = (getter: (idx: number) => boolean) => {
    let linePenalty = 0
    let runColor = getter(0)
    let runLen = 1
    for (let i = 1; i < size; i += 1) {
      const cur = getter(i)
      if (cur === runColor) {
        runLen += 1
      } else {
        if (runLen >= 5) linePenalty += 3 + (runLen - 5)
        runColor = cur
        runLen = 1
      }
    }
    if (runLen >= 5) linePenalty += 3 + (runLen - 5)

    // N3: 10111010000 or 00001011101 (11-module window)
    for (let i = 0; i <= size - 11; i += 1) {
      const p1 =
        getter(i) &&
        !getter(i + 1) &&
        getter(i + 2) &&
        getter(i + 3) &&
        getter(i + 4) &&
        !getter(i + 5) &&
        getter(i + 6) &&
        !getter(i + 7) &&
        !getter(i + 8) &&
        !getter(i + 9) &&
        !getter(i + 10)
      const p2 =
        !getter(i) &&
        !getter(i + 1) &&
        !getter(i + 2) &&
        !getter(i + 3) &&
        getter(i + 4) &&
        !getter(i + 5) &&
        getter(i + 6) &&
        getter(i + 7) &&
        getter(i + 8) &&
        !getter(i + 9) &&
        getter(i + 10)
      if (p1 || p2) linePenalty += 40
    }
    return linePenalty
  }

  for (let r = 0; r < size; r += 1) {
    penalty += scoreLine((c) => grid[r][c])
  }
  for (let c = 0; c < size; c += 1) {
    penalty += scoreLine((r) => grid[r][c])
  }

  // N2: 2x2 blocks
  let darkCount = 0
  for (let r = 0; r < size; r += 1) {
    for (let c = 0; c < size; c += 1) {
      const val = grid[r][c]
      if (val) darkCount += 1
      if (
        r < size - 1 &&
        c < size - 1 &&
        val === grid[r][c + 1] &&
        val === grid[r + 1][c] &&
        val === grid[r + 1][c + 1]
      ) {
        penalty += 3
      }
    }
  }

  // N4: dark module ratio deviation from 50%
  const darkPct = (darkCount * 100) / (size * size)
  const k = Math.floor(Math.abs(darkPct - 50) / 5)
  penalty += k * 10

  return penalty
}

/**
 * Encodes a UTF-8 string into a square boolean QR module matrix (true = dark module).
 */
export function encodeQrMatrix(text: string): boolean[][] {
  const bytes = new TextEncoder().encode(text)
  const spec = selectSpec(bytes.length)
  const dataCodewords = encodeBytePayload(bytes, spec)
  const finalCodewords = interleaveBlocks(dataCodewords, spec)

  const { grid: baseGrid, isFunc } = placeFunctionPatterns(spec.version)
  placeDataBits(baseGrid, isFunc, finalCodewords)

  const size = baseGrid.length
  let bestGrid = baseGrid
  let bestPenalty = Number.POSITIVE_INFINITY

  for (let maskId = 0; maskId < 8; maskId += 1) {
    const candidate = cloneMatrix(baseGrid)
    for (let r = 0; r < size; r += 1) {
      for (let c = 0; c < size; c += 1) {
        if (!isFunc[r][c] && shouldMask(maskId, r, c)) {
          candidate[r][c] = !candidate[r][c]
        }
      }
    }
    writeFormatInfo(candidate, spec.ecLevel, maskId)
    const penalty = evaluatePenalty(candidate)
    if (penalty < bestPenalty) {
      bestPenalty = penalty
      bestGrid = candidate
    }
  }

  return bestGrid
}

/**
 * Renders a standalone SVG QR Code with a 4-module white quiet zone for reliable mobile scanning.
 */
export function generateQrSvg(text: string): string {
  const matrix = encodeQrMatrix(text)
  const size = matrix.length
  const quiet = 4
  const total = size + quiet * 2

  const parts: string[] = []
  for (let r = 0; r < size; r += 1) {
    let c = 0
    while (c < size) {
      if (!matrix[r][c]) {
        c += 1
        continue
      }
      const start = c
      while (c < size && matrix[r][c]) {
        c += 1
      }
      const width = c - start
      parts.push(`M${start + quiet} ${r + quiet}h${width}v1h-${width}z`)
    }
  }

  return (
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${total} ${total}" ` +
    `shape-rendering="crispEdges" role="img" aria-label="QR Code">` +
    `<rect width="${total}" height="${total}" fill="#ffffff"/>` +
    `<path d="${parts.join('')}" fill="#000000"/>` +
    `</svg>`
  )
}
