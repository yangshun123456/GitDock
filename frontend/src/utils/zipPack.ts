// Minimal zero-dependency PKZIP (Store / method 0) archive builder with UTF-8 filename flag.

export interface ZipFileEntry {
  name: string
  content: string | Uint8Array
}

const crcTable = (() => {
  const table = new Uint32Array(256)
  for (let i = 0; i < 256; i++) {
    let c = i
    for (let k = 0; k < 8; k++) {
      c = (c & 1) !== 0 ? 0xedb88320 ^ (c >>> 1) : c >>> 1
    }
    table[i] = c >>> 0
  }
  return table
})()

function crc32(data: Uint8Array): number {
  let crc = 0xffffffff
  for (let i = 0; i < data.length; i++) {
    crc = crcTable[(crc ^ data[i]) & 0xff] ^ (crc >>> 8)
  }
  return (crc ^ 0xffffffff) >>> 0
}

function dosDateTime(now = new Date()): { time: number; date: number } {
  const year = Math.max(1980, now.getFullYear())
  const time = ((now.getHours() & 0x1f) << 11) | ((now.getMinutes() & 0x3f) << 5) | ((now.getSeconds() >> 1) & 0x1f)
  const date = (((year - 1980) & 0x7f) << 9) | (((now.getMonth() + 1) & 0x0f) << 5) | (now.getDate() & 0x1f)
  return { time, date }
}

export function createZipBytes(entries: ZipFileEntry[]): Uint8Array {
  const encoder = new TextEncoder()
  const { time, date } = dosDateTime()

  interface Prepared {
    nameBytes: Uint8Array
    dataBytes: Uint8Array
    crc: number
    offset: number
  }

  const prepared: Prepared[] = []
  let localTotal = 0
  let centralTotal = 0

  for (const entry of entries) {
    const cleanName = entry.name.replace(/^[/\\]+/, '').replace(/\\/g, '/')
    const nameBytes = encoder.encode(cleanName || 'icon.svg')
    const dataBytes = typeof entry.content === 'string' ? encoder.encode(entry.content) : entry.content
    const crc = crc32(dataBytes)
    prepared.push({ nameBytes, dataBytes, crc, offset: localTotal })
    localTotal += 30 + nameBytes.length + dataBytes.length
    centralTotal += 46 + nameBytes.length
  }

  const totalSize = localTotal + centralTotal + 22
  const out = new Uint8Array(totalSize)
  const view = new DataView(out.buffer)

  let pos = 0
  for (const item of prepared) {
    // Local file header
    view.setUint32(pos, 0x04034b50, true)
    view.setUint16(pos + 4, 20, true) // version needed
    view.setUint16(pos + 6, 0x0800, true) // UTF-8 filename flag
    view.setUint16(pos + 8, 0, true) // compression method: store
    view.setUint16(pos + 10, time, true)
    view.setUint16(pos + 12, date, true)
    view.setUint32(pos + 14, item.crc, true)
    view.setUint32(pos + 18, item.dataBytes.length, true)
    view.setUint32(pos + 22, item.dataBytes.length, true)
    view.setUint16(pos + 26, item.nameBytes.length, true)
    view.setUint16(pos + 28, 0, true) // extra len
    pos += 30
    out.set(item.nameBytes, pos)
    pos += item.nameBytes.length
    out.set(item.dataBytes, pos)
    pos += item.dataBytes.length
  }

  const centralStart = pos
  for (const item of prepared) {
    // Central directory header
    view.setUint32(pos, 0x02014b50, true)
    view.setUint16(pos + 4, 20, true) // version made by
    view.setUint16(pos + 6, 20, true) // version needed
    view.setUint16(pos + 8, 0x0800, true) // UTF-8 flag
    view.setUint16(pos + 10, 0, true) // store
    view.setUint16(pos + 12, time, true)
    view.setUint16(pos + 14, date, true)
    view.setUint32(pos + 16, item.crc, true)
    view.setUint32(pos + 20, item.dataBytes.length, true)
    view.setUint32(pos + 24, item.dataBytes.length, true)
    view.setUint16(pos + 28, item.nameBytes.length, true)
    view.setUint16(pos + 30, 0, true) // extra
    view.setUint16(pos + 32, 0, true) // comment
    view.setUint16(pos + 34, 0, true) // disk
    view.setUint16(pos + 36, 0, true) // internal attr
    view.setUint32(pos + 38, 0, true) // external attr
    view.setUint32(pos + 42, item.offset, true)
    pos += 46
    out.set(item.nameBytes, pos)
    pos += item.nameBytes.length
  }

  // End of central directory record
  view.setUint32(pos, 0x06054b50, true)
  view.setUint16(pos + 4, 0, true)
  view.setUint16(pos + 6, 0, true)
  view.setUint16(pos + 8, prepared.length, true)
  view.setUint16(pos + 10, prepared.length, true)
  view.setUint32(pos + 12, centralTotal, true)
  view.setUint32(pos + 16, centralStart, true)
  view.setUint16(pos + 20, 0, true)

  return out
}

export function createZipBlob(entries: ZipFileEntry[]): Blob {
  const bytes = createZipBytes(entries)
  const copy = new Uint8Array(bytes.byteLength)
  copy.set(bytes)
  return new Blob([copy.buffer], { type: 'application/zip' })
}
