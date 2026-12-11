export interface JsonValidationResult {
  valid: boolean
  summary: string
  error: string
  line?: number
  column?: number
}

function locateErrorOffset(raw: string, message: string): { line?: number; column?: number } {
  // Handle Chromium/V8 "at position N" or "line X column Y"
  const lcMatch = /line\s+(\d+)\s+column\s+(\d+)/i.exec(message)
  if (lcMatch) {
    return { line: Number(lcMatch[1]), column: Number(lcMatch[2]) }
  }
  const posMatch = /position\s+(\d+)/i.exec(message)
  if (posMatch) {
    const offset = Number(posMatch[1])
    let line = 1
    let col = 1
    for (let i = 0; i < Math.min(offset, raw.length); i++) {
      if (raw[i] === '\n') {
        line++
        col = 1
      } else {
        col++
      }
    }
    return { line, column: col }
  }
  return {}
}

export function validateJson(raw: string): JsonValidationResult {
  const trimmed = raw.trim()
  if (!trimmed) {
    return { valid: false, summary: '', error: '' }
  }
  try {
    const parsed = JSON.parse(trimmed)
    let summary = '合法 JSON'
    if (Array.isArray(parsed)) {
      summary = `合法 JSON · 数组 (${parsed.length} 项)`
    } else if (parsed !== null && typeof parsed === 'object') {
      summary = `合法 JSON · 对象 (${Object.keys(parsed).length} 个键)`
    } else {
      summary = `合法 JSON · ${typeof parsed === 'string' ? '字符串' : parsed === null ? 'null' : typeof parsed}`
    }
    return { valid: true, summary, error: '' }
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err)
    const loc = locateErrorOffset(raw, msg)
    return {
      valid: false,
      summary: '',
      error: loc.line ? `第 ${loc.line} 行 第 ${loc.column} 列：${msg}` : msg,
      line: loc.line,
      column: loc.column
    }
  }
}

export function formatJson(raw: string, spaces = 2): string {
  const parsed = JSON.parse(raw)
  return JSON.stringify(parsed, null, spaces)
}

export function minifyJson(raw: string): string {
  const parsed = JSON.parse(raw)
  return JSON.stringify(parsed)
}

export function escapeJsonString(raw: string): string {
  const trimmed = raw.trim()
  if (!trimmed) return ''
  // If valid JSON, minify first so escaped string is compact & clean; otherwise escape raw text
  try {
    const compact = JSON.stringify(JSON.parse(trimmed))
    return JSON.stringify(compact)
  } catch {
    return JSON.stringify(raw)
  }
}

export function unescapeJsonString(raw: string, spaces = 2): string {
  const trimmed = raw.trim()
  if (!trimmed) return ''
  let unescaped: string
  if (trimmed.startsWith('"') && trimmed.endsWith('"')) {
    const parsed = JSON.parse(trimmed)
    unescaped = typeof parsed === 'string' ? parsed : JSON.stringify(parsed, null, spaces)
  } else {
    // Handle bare escaped string such as {\"a\":1}
    unescaped = JSON.parse(`"${trimmed.replace(/(?<!\\)"/g, '\\"')}"`)
  }
  try {
    return JSON.stringify(JSON.parse(unescaped), null, spaces)
  } catch {
    return unescaped
  }
}

function deepSortKeys(value: unknown): unknown {
  if (Array.isArray(value)) {
    return value.map(deepSortKeys)
  }
  if (value !== null && typeof value === 'object') {
    const out: Record<string, unknown> = {}
    for (const k of Object.keys(value as Record<string, unknown>).sort((a, b) => a.localeCompare(b))) {
      out[k] = deepSortKeys((value as Record<string, unknown>)[k])
    }
    return out
  }
  return value
}

export function sortJsonKeys(raw: string, spaces = 2): string {
  const parsed = JSON.parse(raw)
  return JSON.stringify(deepSortKeys(parsed), null, spaces)
}

function toPascalCase(key: string): string {
  const parts = key.replace(/[^a-zA-Z0-9]+/g, ' ').trim().split(/\s+/).filter(Boolean)
  if (parts.length === 0) return 'Item'
  const out = parts.map((p) => p[0].toUpperCase() + p.slice(1)).join('')
  return /^\d/.test(out) ? `Field${out}` : out
}

function isValidTsIdent(key: string): boolean {
  return /^[a-zA-Z_$][a-zA-Z0-9_$]*$/.test(key)
}

export function jsonToTypeScript(raw: string, rootName = 'Root'): string {
  const parsed = JSON.parse(raw)
  const interfaces: string[] = []
  const usedNames = new Set<string>()

  const uniqueName = (base: string): string => {
    let name = base
    let n = 2
    while (usedNames.has(name)) {
      name = `${base}${n++}`
    }
    usedNames.add(name)
    return name
  }

  const inferType = (val: unknown, hint: string): string => {
    if (val === null) return 'null'
    if (Array.isArray(val)) {
      if (val.length === 0) return 'unknown[]'
      const elemTypes = Array.from(new Set(val.map((item) => inferType(item, `${hint}Item`))))
      const union = elemTypes.length === 1 ? elemTypes[0] : `(${elemTypes.join(' | ')})`
      return `${union}[]`
    }
    switch (typeof val) {
      case 'string':
        return 'string'
      case 'number':
        return 'number'
      case 'boolean':
        return 'boolean'
      case 'object': {
        const obj = val as Record<string, unknown>
        const ifaceName = uniqueName(toPascalCase(hint))
        const fields = Object.entries(obj).map(([k, v]) => {
          const propKey = isValidTsIdent(k) ? k : JSON.stringify(k)
          return `  ${propKey}: ${inferType(v, k)}`
        })
        interfaces.push(`export interface ${ifaceName} {\n${fields.join('\n')}\n}`)
        return ifaceName
      }
      default:
        return 'unknown'
    }
  }

  const rootType = inferType(parsed, rootName)
  if (interfaces.length === 0) {
    return `export type ${rootName} = ${rootType}\n`
  }
  if (!interfaces[interfaces.length - 1].startsWith(`export interface ${rootName} `)) {
    return `${interfaces.reverse().join('\n\n')}\n\nexport type ${rootName} = ${rootType}\n`
  }
  return `${interfaces.reverse().join('\n\n')}\n`
}

export function jsonToGoStruct(raw: string, rootName = 'AutoGenerated'): string {
  const parsed = JSON.parse(raw)
  const structs: string[] = []
  const usedNames = new Set<string>()

  const uniqueName = (base: string): string => {
    let name = base
    let n = 2
    while (usedNames.has(name)) {
      name = `${base}${n++}`
    }
    usedNames.add(name)
    return name
  }

  const inferGoType = (val: unknown, hint: string): string => {
    if (val === null) return 'any'
    if (Array.isArray(val)) {
      if (val.length === 0) return '[]any'
      const firstType = inferGoType(val[0], `${hint}Item`)
      return `[]${firstType}`
    }
    switch (typeof val) {
      case 'string':
        return 'string'
      case 'boolean':
        return 'bool'
      case 'number':
        return Number.isInteger(val) ? 'int' : 'float64'
      case 'object': {
        const obj = val as Record<string, unknown>
        const structName = uniqueName(toPascalCase(hint))
        const fields = Object.entries(obj).map(([k, v]) => {
          const fieldName = toPascalCase(k)
          const goType = inferGoType(v, k)
          return `\t${fieldName} ${goType} \`json:"${k}"\``
        })
        structs.push(`type ${structName} struct {\n${fields.join('\n')}\n}`)
        return structName
      }
      default:
        return 'any'
    }
  }

  const rootType = inferGoType(parsed, rootName)
  if (structs.length === 0) {
    return `type ${rootName} ${rootType}\n`
  }
  if (!structs[structs.length - 1].startsWith(`type ${rootName} struct`)) {
    return `${structs.reverse().join('\n\n')}\n\ntype ${rootName} ${rootType}\n`
  }
  return `${structs.reverse().join('\n\n')}\n`
}
