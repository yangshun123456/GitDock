import { describe, expect, it } from 'vitest'
import { encodeQrMatrix, generateQrSvg } from './qrSvg'

function assertFinderPattern(matrix: boolean[][], top: number, left: number) {
  for (let r = 0; r < 7; r += 1) {
    for (let c = 0; c < 7; c += 1) {
      const onOuterBorder = r === 0 || r === 6 || c === 0 || c === 6
      const inCenter = r >= 2 && r <= 4 && c >= 2 && c <= 4
      const expected = onOuterBorder || inCenter
      expect(matrix[top + r][left + c]).toBe(expected)
    }
  }
}

describe('qrSvg offline QR encoder', () => {
  it('generates valid standalone SVG for typical LAN setup URL', () => {
    const url = 'http://192.168.1.10:8899/setup'
    const svg = generateQrSvg(url)

    expect(svg.startsWith('<svg xmlns="http://www.w3.org/2000/svg"')).toBe(true)
    expect(svg.endsWith('</svg>')).toBe(true)
    expect(svg).toContain('fill="#ffffff"')
    expect(svg).toContain('fill="#000000"')

    const viewBoxMatch = svg.match(/viewBox="0 0 (\d+) (\d+)"/)
    expect(viewBoxMatch).not.toBeNull()
    const width = Number(viewBoxMatch![1])
    const height = Number(viewBoxMatch![2])
    expect(width).toBe(height)

    const matrix = encodeQrMatrix(url)
    expect(width).toBe(matrix.length + 8) // 4-module quiet zone on every side
    expect((matrix.length - 21) % 4).toBe(0)
  })

  it('produces valid ISO 18004 finder patterns, timing strips, and dark module', () => {
    const matrix = encodeQrMatrix('http://192.168.1.10:8899/setup')
    const size = matrix.length

    assertFinderPattern(matrix, 0, 0)
    assertFinderPattern(matrix, 0, size - 7)
    assertFinderPattern(matrix, size - 7, 0)

    // Separator lines around top-left finder
    for (let i = 0; i < 8; i += 1) {
      expect(matrix[7][i]).toBe(false)
      expect(matrix[i][7]).toBe(false)
    }

    // Timing strips on row 6 and col 6
    for (let i = 8; i <= size - 9; i += 1) {
      expect(matrix[6][i]).toBe(i % 2 === 0)
      expect(matrix[i][6]).toBe(i % 2 === 0)
    }

    // Mandatory dark module at (size - 8, 8)
    expect(matrix[size - 8][8]).toBe(true)
  })

  it('encodes short, 80+ character, and 150+ UTF-8 byte URLs deterministically without throwing', () => {
    const shortUrl = 'http://10.0.0.1:8899/setup'
    const mediumUrl =
      'http://192.168.123.45:8899/setup?device=iphone16pro&mode=lan&source=gitdock-desktop'
    const longUtf8Url =
      'https://proxy.gitdock.local:8899/setup?name=开发调试设备移动测试&token=0123456789abcdef0123456789abcdef0123456789abcdef&env=staging-cluster-cn-east-1'
    const fallbackLevelLUrl =
      'https://proxy.gitdock.local:8899/setup?payload=' + 'x'.repeat(190)

    expect(mediumUrl.length).toBeGreaterThanOrEqual(80)
    expect(new TextEncoder().encode(longUtf8Url).length).toBeGreaterThanOrEqual(150)
    expect(new TextEncoder().encode(fallbackLevelLUrl).length).toBeGreaterThan(213)

    const svgShort = generateQrSvg(shortUrl)
    const svgShortAgain = generateQrSvg(shortUrl)
    const svgMedium = generateQrSvg(mediumUrl)
    const svgLong = generateQrSvg(longUtf8Url)
    const svgLevelL = generateQrSvg(fallbackLevelLUrl)

    expect(svgShort).toBe(svgShortAgain)
    expect(svgMedium).toContain('<path')
    expect(svgLong).toContain('<path')
    expect(svgLevelL).toContain('<path')

    const mShort = encodeQrMatrix(shortUrl)
    const mLong = encodeQrMatrix(longUtf8Url)
    expect(mLong.length).toBeGreaterThan(mShort.length)
    assertFinderPattern(mLong, 0, 0)
    assertFinderPattern(mLong, 0, mLong.length - 7)
    assertFinderPattern(mLong, mLong.length - 7, 0)
  })

  it('round-trips format info, unmasking, and byte payload across versions 1..10', () => {
    const samples = [
      'http://10.0.0.1',
      'http://192.168.1.10:8899/setup',
      'https://proxy.gitdock.local:8899/setup?name=开发调试设备移动测试&token=0123456789abcdef0123456789abcdef0123456789abcdef&env=staging-cluster-cn-east-1',
      'https://proxy.gitdock.local:8899/setup?payload=' + 'x'.repeat(190)
    ]

    for (const input of samples) {
      const m = encodeQrMatrix(input)
      const size = m.length
      const version = (size - 21) / 4 + 1

      // Read Strip 1 format info (15 bits, MSB=bit14 at (8,0) .. LSB=bit0 at (0,8))
      const strip1Bits = [
        m[8][0], m[8][1], m[8][2], m[8][3], m[8][4], m[8][5],
        m[8][7], m[8][8], m[7][8],
        m[5][8], m[4][8], m[3][8], m[2][8], m[1][8], m[0][8]
      ]
      const strip2Bits = [
        m[size - 1][8], m[size - 2][8], m[size - 3][8], m[size - 4][8],
        m[size - 5][8], m[size - 6][8], m[size - 7][8],
        m[8][size - 8], m[8][size - 7], m[8][size - 6], m[8][size - 5],
        m[8][size - 4], m[8][size - 3], m[8][size - 2], m[8][size - 1]
      ]
      expect(strip1Bits).toEqual(strip2Bits)

      let rawFmt = 0
      for (const b of strip1Bits) rawFmt = (rawFmt << 1) | (b ? 1 : 0)
      const unmaskedFmt = rawFmt ^ 0x5412
      const fmtData = unmaskedFmt >> 10
      const maskId = fmtData & 0b111
      const ecBits = (fmtData >> 3) & 0b11
      expect([0, 1]).toContain(ecBits) // M=0 or L=1

      // Rebuild function mask to extract bitstream
      const isFunc = Array.from({ length: size }, () => Array<boolean>(size).fill(false))
      for (let r = 0; r < 9; r += 1) {
        for (let c = 0; c < 9; c += 1) isFunc[r][c] = true
      }
      for (let r = 0; r < 9; r += 1) {
        for (let c = size - 8; c < size; c += 1) isFunc[r][c] = true
      }
      for (let r = size - 8; r < size; r += 1) {
        for (let c = 0; c < 9; c += 1) isFunc[r][c] = true
      }
      for (let i = 0; i < size; i += 1) {
        isFunc[6][i] = true
        isFunc[i][6] = true
      }
      const alignMap: Record<number, number[]> = {
        1: [], 2: [6, 18], 3: [6, 22], 4: [6, 26], 5: [6, 30],
        6: [6, 34], 7: [6, 22, 38], 8: [6, 24, 42], 9: [6, 26, 46], 10: [6, 28, 50]
      }
      for (const r of alignMap[version]) {
        for (const c of alignMap[version]) {
          if ((r <= 8 && c <= 8) || (r <= 8 && c >= size - 8) || (r >= size - 8 && c <= 8)) continue
          for (let dr = -2; dr <= 2; dr += 1) {
            for (let dc = -2; dc <= 2; dc += 1) isFunc[r + dr][c + dc] = true
          }
        }
      }
      if (version >= 7) {
        for (let a = 0; a < 6; a += 1) {
          for (let b = size - 11; b <= size - 9; b += 1) {
            isFunc[b][a] = true
            isFunc[a][b] = true
          }
        }
      }

      const maskFn = (id: number, r: number, c: number) => {
        if (id === 0) return (r + c) % 2 === 0
        if (id === 1) return r % 2 === 0
        if (id === 2) return c % 3 === 0
        if (id === 3) return (r + c) % 3 === 0
        if (id === 4) return (Math.floor(r / 2) + Math.floor(c / 3)) % 2 === 0
        if (id === 5) return ((r * c) % 2) + ((r * c) % 3) === 0
        if (id === 6) return (((r * c) % 2) + ((r * c) % 3)) % 2 === 0
        return (((r + c) % 2) + ((r * c) % 3)) % 2 === 0
      }

      // Extract interleaved codewords
      const bits: number[] = []
      let rightCol = size - 1
      let upward = true
      while (rightCol >= 1) {
        if (rightCol === 6) rightCol -= 1
        for (let step = 0; step < size; step += 1) {
          const r = upward ? size - 1 - step : step
          for (let offset = 0; offset < 2; offset += 1) {
            const c = rightCol - offset
            if (!isFunc[r][c]) {
              const bit = m[r][c] !== maskFn(maskId, r, c)
              bits.push(bit ? 1 : 0)
            }
          }
        }
        upward = !upward
        rightCol -= 2
      }

      const cw: number[] = []
      for (let i = 0; i + 8 <= bits.length; i += 8) {
        let b = 0
        for (let j = 0; j < 8; j += 1) b = (b << 1) | bits[i + j]
        cw.push(b)
      }

      // For single-block versions (1..3) cw[0..dataLen-1] is contiguous;
      // for multi-block versions, first byte of block 0 is cw[0] (mode+high nibble)
      const blockCountByVerAndEc: Record<string, [number, number, number, number]> = {
        '1-0': [1, 16, 0, 0], '2-0': [1, 28, 0, 0], '3-0': [1, 44, 0, 0],
        '4-0': [2, 32, 0, 0], '5-0': [2, 43, 0, 0], '6-0': [4, 27, 0, 0],
        '7-0': [4, 31, 0, 0], '8-0': [2, 38, 2, 39], '9-0': [3, 36, 2, 37],
        '10-0': [4, 43, 1, 44], '10-1': [2, 68, 2, 69]
      }
      const [g1B, g1D, g2B, g2D] = blockCountByVerAndEc[`${version}-${ecBits}`]
      const blocks: number[][] = [
        ...Array.from({ length: g1B }, () => [] as number[]),
        ...Array.from({ length: g2B }, () => [] as number[])
      ]
      let idx = 0
      const maxD = Math.max(g1D, g2D)
      for (let col = 0; col < maxD; col += 1) {
        for (let b = 0; b < blocks.length; b += 1) {
          const cap = b < g1B ? g1D : g2D
          if (col < cap) blocks[b].push(cw[idx++])
        }
      }
      const dataBytes = blocks.flat()
      const dataBits: number[] = []
      for (const b of dataBytes) {
        for (let k = 7; k >= 0; k -= 1) dataBits.push((b >> k) & 1)
      }
      const readBits = (pos: number, len: number) => {
        let v = 0
        for (let i = 0; i < len; i += 1) v = (v << 1) | dataBits[pos + i]
        return v
      }
      expect(readBits(0, 4)).toBe(0b0100) // Byte mode
      const ccLen = version >= 10 ? 16 : 8
      const byteLen = readBits(4, ccLen)
      const payload = new Uint8Array(byteLen)
      for (let i = 0; i < byteLen; i += 1) {
        payload[i] = readBits(4 + ccLen + i * 8, 8)
      }
      expect(new TextDecoder().decode(payload)).toBe(input)
    }
  })

  it('throws a descriptive error when payload exceeds supported capacity', () => {
    const oversized = 'https://example.com/' + 'a'.repeat(400)
    expect(() => generateQrSvg(oversized)).toThrow()
  })
})
