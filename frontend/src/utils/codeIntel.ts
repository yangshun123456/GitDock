import type { ExportedSymbol, SymbolLocation, SymbolSearchResult } from '../api/wails'
import { isExternalFileKey } from './externalFile'

export interface ParsedImport {
  specifier: string
  rawStart: number // start index of path content inside quotes
  rawEnd: number // end index of path content inside quotes
  isDefault: boolean
  isNamespace: boolean
  localName: string
  importedName: string
  nameStart: number
  nameEnd: number
}

export interface ParsedSymbolDef {
  name: string
  kind: 'function' | 'class' | 'method' | 'const' | 'type' | 'variable'
  detail: string
  line: number // 1-based
  col: number // 1-based
  start: number // 0-based char offset of identifier start
  end: number // 0-based char offset of identifier end
}

export type InspectedTarget =
  | { kind: 'import-path'; specifier: string; from: number; to: number }
  | {
      kind: 'import-symbol'
      localName: string
      importedName: string
      specifier: string
      isDefault: boolean
      from: number
      to: number
    }
  | { kind: 'definition'; symbol: string; line: number; col: number; from: number; to: number }
  | { kind: 'usage'; symbol: string; line: number; col: number; from: number; to: number }

export interface ImportPathCursorContext {
  kind: 'import-path'
  prefix: string
  from: number
  to: number
}

export interface NamedImportCursorContext {
  kind: 'named-import'
  specifier: string
  prefix: string
  from: number
  to: number
}

const JS_KEYWORDS = new Set([
  'as', 'async', 'await', 'break', 'case', 'catch', 'class', 'const', 'continue', 'debugger',
  'default', 'delete', 'do', 'else', 'enum', 'export', 'extends', 'false', 'finally', 'for',
  'from', 'function', 'if', 'implements', 'import', 'in', 'instanceof', 'interface', 'let',
  'new', 'null', 'of', 'package', 'private', 'protected', 'public', 'readonly', 'return',
  'static', 'super', 'switch', 'this', 'throw', 'true', 'try', 'type', 'typeof', 'undefined',
  'var', 'void', 'while', 'with', 'yield'
])

const GO_KEYWORDS = new Set([
  'break', 'case', 'chan', 'const', 'continue', 'default', 'defer', 'else', 'fallthrough',
  'for', 'func', 'go', 'goto', 'if', 'import', 'interface', 'map', 'package', 'range',
  'return', 'select', 'struct', 'switch', 'type', 'var', 'true', 'false', 'nil', 'iota'
])

const IDENT_CHAR_RE = /[A-Za-z0-9_$]/
const VALID_IDENT_RE = /^[A-Za-z_$][A-Za-z0-9_$]*$/

function getExt(filePath: string): string {
  const clean = filePath.toLowerCase().split(/[?#]/)[0]
  const dot = clean.lastIndexOf('.')
  return dot >= 0 ? clean.slice(dot) : ''
}

function isGoFile(filePath: string): boolean {
  return getExt(filePath) === '.go'
}

function isHtmlFile(filePath: string): boolean {
  const ext = getExt(filePath)
  return ext === '.html' || ext === '.htm'
}

function isCssFile(filePath: string): boolean {
  const ext = getExt(filePath)
  return ext === '.css' || ext === '.scss' || ext === '.less'
}

function isVueFile(filePath: string): boolean {
  return getExt(filePath) === '.vue'
}

function isKeyword(word: string, filePath: string): boolean {
  return isGoFile(filePath) ? GO_KEYWORDS.has(word) : JS_KEYWORDS.has(word)
}

function buildLineStarts(text: string): number[] {
  const starts = [0]
  for (let i = 0; i < text.length; i++) {
    if (text.charCodeAt(i) === 10) starts.push(i + 1)
  }
  return starts
}

function offsetToLineCol(lineStarts: number[], offset: number): { line: number; col: number } {
  let lo = 0
  let hi = lineStarts.length - 1
  while (lo <= hi) {
    const mid = (lo + hi) >> 1
    if (lineStarts[mid] <= offset) lo = mid + 1
    else hi = mid - 1
  }
  const idx = Math.max(0, hi)
  return { line: idx + 1, col: offset - lineStarts[idx] + 1 }
}

function truncateLine(line: string, maxLen = 120): string {
  const t = line.trim()
  return t.length <= maxLen ? t : `${t.slice(0, maxLen - 1)}…`
}

interface TextSlice {
  text: string
  offset: number
}

function getScriptSlices(text: string, filePath: string): TextSlice[] {
  if (!isVueFile(filePath)) {
    return [{ text, offset: 0 }]
  }
  const slices: TextSlice[] = []
  const re = /<script\b[^>]*>([\s\S]*?)<\/script>/gi
  let m: RegExpExecArray | null
  while ((m = re.exec(text)) !== null) {
    const openEnd = text.indexOf('>', m.index) + 1
    slices.push({ text: m[1], offset: openEnd })
  }
  return slices
}

/**
 * Masks comments and string literals with spaces while keeping exact character indices & newlines.
 */
function maskCommentsAndStrings(text: string): string {
  const chars = text.split('')
  let i = 0
  const n = chars.length
  while (i < n) {
    const ch = chars[i]
    const next = i + 1 < n ? chars[i + 1] : ''
    if (ch === '/' && next === '/') {
      while (i < n && chars[i] !== '\n') {
        chars[i] = ' '
        i++
      }
      continue
    }
    if (ch === '/' && next === '*') {
      chars[i] = ' '
      chars[i + 1] = ' '
      i += 2
      while (i < n) {
        if (chars[i] === '*' && i + 1 < n && chars[i + 1] === '/') {
          chars[i] = ' '
          chars[i + 1] = ' '
          i += 2
          break
        }
        if (chars[i] !== '\n') chars[i] = ' '
        i++
      }
      continue
    }
    if (ch === "'" || ch === '"' || ch === '`') {
      const quote = ch
      chars[i] = ' '
      i++
      let escaped = false
      while (i < n) {
        const c = chars[i]
        if (c !== '\n') chars[i] = ' '
        i++
        if (escaped) {
          escaped = false
          continue
        }
        if (c === '\\') {
          escaped = true
          continue
        }
        if (c === quote) break
      }
      continue
    }
    i++
  }
  return chars.join('')
}

function parseJSImportsInSlice(sliceText: string, baseOffset: number): ParsedImport[] {
  const out: ParsedImport[] = []

  // 1. ES import with clause: `import <clause> from '<spec>'` (supports multi-line & `import type`)
  const esImportRe = /\bimport\s+(?:type\s+)?([\s\S]*?)\s+from\s+(['"])([^'"\n]+)\2/g
  let m: RegExpExecArray | null
  while ((m = esImportRe.exec(sliceText)) !== null) {
    const full = m[0]
    const clause = m[1]
    const quote = m[2]
    const specifier = m[3]
    // Guard against matching across semicolons or unrelated statements
    if (clause.includes(';')) continue
    const specIdxInFull = full.lastIndexOf(quote + specifier + quote) + 1
    const rawStart = baseOffset + m.index + specIdxInFull
    const rawEnd = rawStart + specifier.length
    const clauseOffsetInSlice = m.index + full.indexOf(clause)

    let addedNamed = false

    // Named block `{ a, b as c }`
    const braceStart = clause.indexOf('{')
    const braceEnd = clause.lastIndexOf('}')
    if (braceStart >= 0 && braceEnd > braceStart) {
      const inner = clause.slice(braceStart + 1, braceEnd)
      const innerBase = baseOffset + clauseOffsetInSlice + braceStart + 1
      const itemRe = /\b(?:type\s+)?([A-Za-z_$][A-Za-z0-9_$]*)(?:\s+as\s+([A-Za-z_$][A-Za-z0-9_$]*))?/g
      let im: RegExpExecArray | null
      while ((im = itemRe.exec(inner)) !== null) {
        const importedName = im[1]
        const localName = im[2] || importedName
        const nameRelStart = im[2] ? im.index + im[0].lastIndexOf(im[2]) : im.index + im[0].indexOf(im[1])
        const nameStart = innerBase + nameRelStart
        const nameEnd = nameStart + localName.length
        out.push({
          specifier,
          rawStart,
          rawEnd,
          isDefault: false,
          isNamespace: false,
          localName,
          importedName,
          nameStart,
          nameEnd
        })
        addedNamed = true
      }
    }

    // Namespace `* as ns`
    const nsMatch = /\*\s+as\s+([A-Za-z_$][A-Za-z0-9_$]*)/.exec(clause)
    if (nsMatch) {
      const localName = nsMatch[1]
      const nameStart = baseOffset + clauseOffsetInSlice + nsMatch.index + nsMatch[0].lastIndexOf(localName)
      out.push({
        specifier,
        rawStart,
        rawEnd,
        isDefault: false,
        isNamespace: true,
        localName,
        importedName: '*',
        nameStart,
        nameEnd: nameStart + localName.length
      })
      addedNamed = true
    }

    // Default import (before comma or alone when no `{` and no `*`)
    const beforeSpecial = clause.split(/[{(,*]/)[0].trim()
    if (beforeSpecial && VALID_IDENT_RE.test(beforeSpecial)) {
      const idx = clause.indexOf(beforeSpecial)
      const nameStart = baseOffset + clauseOffsetInSlice + idx
      out.push({
        specifier,
        rawStart,
        rawEnd,
        isDefault: true,
        isNamespace: false,
        localName: beforeSpecial,
        importedName: 'default',
        nameStart,
        nameEnd: nameStart + beforeSpecial.length
      })
      addedNamed = true
    }

    if (!addedNamed) {
      out.push({
        specifier,
        rawStart,
        rawEnd,
        isDefault: false,
        isNamespace: false,
        localName: '',
        importedName: '',
        nameStart: -1,
        nameEnd: -1
      })
    }
  }

  // 2. Side-effect import: `import './style.css'`
  const sideEffectRe = /(?:^|[;\n])\s*import\s+(['"])([^'"\n]+)\1/g
  while ((m = sideEffectRe.exec(sliceText)) !== null) {
    const quote = m[1]
    const specifier = m[2]
    const specIdx = m[0].lastIndexOf(quote + specifier + quote) + 1
    const rawStart = baseOffset + m.index + specIdx
    out.push({
      specifier,
      rawStart,
      rawEnd: rawStart + specifier.length,
      isDefault: false,
      isNamespace: false,
      localName: '',
      importedName: '',
      nameStart: -1,
      nameEnd: -1
    })
  }

  // 3. Re-export `export ... from './x'`
  const reExportRe = /\bexport\s+(?:\*(?:\s+as\s+[A-Za-z_$][A-Za-z0-9_$]*)?|\{[^}]*\})\s+from\s+(['"])([^'"\n]+)\1/g
  while ((m = reExportRe.exec(sliceText)) !== null) {
    const quote = m[1]
    const specifier = m[2]
    const specIdx = m[0].lastIndexOf(quote + specifier + quote) + 1
    const rawStart = baseOffset + m.index + specIdx
    out.push({
      specifier,
      rawStart,
      rawEnd: rawStart + specifier.length,
      isDefault: false,
      isNamespace: false,
      localName: '',
      importedName: '',
      nameStart: -1,
      nameEnd: -1
    })
  }

  // 4. `require('...')` and dynamic `import('...')`
  const callImportRe = /\b(?:require|import)\s*\(\s*(['"])([^'"\n]+)\1\s*\)/g
  while ((m = callImportRe.exec(sliceText)) !== null) {
    const quote = m[1]
    const specifier = m[2]
    const specIdx = m[0].lastIndexOf(quote + specifier + quote) + 1
    const rawStart = baseOffset + m.index + specIdx
    out.push({
      specifier,
      rawStart,
      rawEnd: rawStart + specifier.length,
      isDefault: false,
      isNamespace: false,
      localName: '',
      importedName: '',
      nameStart: -1,
      nameEnd: -1
    })
  }

  return out
}

export function parseDocumentImports(text: string, filePath: string): ParsedImport[] {
  const out: ParsedImport[] = []

  if (isHtmlFile(filePath)) {
    const attrRe = /\b(?:src|href)\s*=\s*(['"])([^'"\n]+)\1/gi
    let m: RegExpExecArray | null
    while ((m = attrRe.exec(text)) !== null) {
      const quote = m[1]
      const specifier = m[2]
      const idx = m[0].lastIndexOf(quote + specifier + quote) + 1
      const rawStart = m.index + idx
      out.push({
        specifier,
        rawStart,
        rawEnd: rawStart + specifier.length,
        isDefault: false,
        isNamespace: false,
        localName: '',
        importedName: '',
        nameStart: -1,
        nameEnd: -1
      })
    }
    return out
  }

  if (isCssFile(filePath)) {
    const cssRe = /@import\s+(?:url\(\s*)?(['"])([^'"\n]+)\1|url\(\s*(['"])([^'"\n]+)\3\s*\)/gi
    let m: RegExpExecArray | null
    while ((m = cssRe.exec(text)) !== null) {
      const quote = m[1] || m[3]
      const specifier = m[2] || m[4]
      if (!specifier) continue
      const idx = m[0].lastIndexOf(quote + specifier + quote) + 1
      const rawStart = m.index + idx
      out.push({
        specifier,
        rawStart,
        rawEnd: rawStart + specifier.length,
        isDefault: false,
        isNamespace: false,
        localName: '',
        importedName: '',
        nameStart: -1,
        nameEnd: -1
      })
    }
    return out
  }

  if (isGoFile(filePath)) {
    return out
  }

  for (const slice of getScriptSlices(text, filePath)) {
    out.push(...parseJSImportsInSlice(slice.text, slice.offset))
  }

  if (isVueFile(filePath)) {
    const styleRe = /<style\b[^>]*>([\s\S]*?)<\/style>/gi
    let sm: RegExpExecArray | null
    while ((sm = styleRe.exec(text)) !== null) {
      const openEnd = text.indexOf('>', sm.index) + 1
      for (const ci of parseDocumentImports(sm[1], 'inline.css')) {
        out.push({
          ...ci,
          rawStart: ci.rawStart + openEnd,
          rawEnd: ci.rawEnd + openEnd
        })
      }
    }
  }

  return out
}

export function parseDocumentSymbols(text: string, filePath: string): ParsedSymbolDef[] {
  const lineStarts = buildLineStarts(text)
  const out: ParsedSymbolDef[] = []
  const seenOffsets = new Set<number>()

  const pushDef = (
    name: string,
    kind: ParsedSymbolDef['kind'],
    start: number,
    rawLine: string
  ) => {
    if (!VALID_IDENT_RE.test(name) || isKeyword(name, filePath) || seenOffsets.has(start)) return
    seenOffsets.add(start)
    const { line, col } = offsetToLineCol(lineStarts, start)
    out.push({
      name,
      kind,
      detail: truncateLine(rawLine, 90),
      line,
      col,
      start,
      end: start + name.length
    })
  }

  if (isGoFile(filePath)) {
    const lines = text.split('\n')
    for (let idx = 0; idx < lines.length; idx++) {
      const rawLine = lines[idx]
      const trimmed = rawLine.trim()
      if (!trimmed || trimmed.startsWith('//')) continue
      const lineOffset = lineStarts[idx]

      const fnM = /^\s*func\s+(?:\([^)]*\)\s*)?([A-Za-z_][A-Za-z0-9_]*)\s*\(/.exec(rawLine)
      if (fnM) {
        const start = lineOffset + rawLine.indexOf(fnM[1], fnM.index)
        pushDef(fnM[1], 'function', start, rawLine)
        continue
      }
      const typeM = /^\s*type\s+([A-Za-z_][A-Za-z0-9_]*)\b/.exec(rawLine)
      if (typeM) {
        const start = lineOffset + rawLine.indexOf(typeM[1], typeM.index)
        pushDef(typeM[1], 'type', start, rawLine)
        continue
      }
      const varM = /^\s*(?:const|var)\s+([A-Za-z_][A-Za-z0-9_]*)\b/.exec(rawLine)
      if (varM) {
        const start = lineOffset + rawLine.indexOf(varM[1], varM.index)
        pushDef(varM[1], 'const', start, rawLine)
      }
    }
    return out
  }

  if (isHtmlFile(filePath) || isCssFile(filePath)) {
    return out
  }

  for (const slice of getScriptSlices(text, filePath)) {
    const masked = maskCommentsAndStrings(slice.text)
    const rawLines = slice.text.split('\n')
    const maskedLines = masked.split('\n')
    let relOffset = 0

    for (let i = 0; i < maskedLines.length; i++) {
      const mLine = maskedLines[i]
      const rawLine = rawLines[i] || ''
      const lineAbsStart = slice.offset + relOffset
      relOffset += rawLine.length + 1

      const trimmed = mLine.trim()
      if (!trimmed) continue

      let m: RegExpExecArray | null
      // 1. function declaration
      if ((m = /^\s*(?:export\s+(?:default\s+)?)?(?:declare\s+)?(?:async\s+)?function\*?\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*[<(]/.exec(mLine))) {
        const idx = mLine.indexOf(m[1], m.index + m[0].indexOf('function'))
        pushDef(m[1], 'function', lineAbsStart + idx, rawLine)
        continue
      }
      // 2. class declaration
      if ((m = /^\s*(?:export\s+(?:default\s+)?)?(?:declare\s+)?(?:abstract\s+)?class\s+([A-Za-z_$][A-Za-z0-9_$]*)\b/.exec(mLine))) {
        const idx = mLine.indexOf(m[1], m.index + m[0].indexOf('class'))
        pushDef(m[1], 'class', lineAbsStart + idx, rawLine)
        continue
      }
      // 3. interface / type / enum
      if ((m = /^\s*(?:export\s+)?(?:declare\s+)?(interface|type|enum)\s+([A-Za-z_$][A-Za-z0-9_$]*)\b/.exec(mLine))) {
        const idx = mLine.indexOf(m[2], m.index + m[0].indexOf(m[1]) + m[1].length)
        pushDef(m[2], 'type', lineAbsStart + idx, rawLine)
        continue
      }
      // 4. const/let/var declaration (detect arrow fn or function expr vs variable)
      if ((m = /^\s*(?:export\s+)?(?:declare\s+)?(const|let|var)\s+([A-Za-z_$][A-Za-z0-9_$]*)\b(.*)/.exec(mLine))) {
        const name = m[2]
        const rest = m[3] || ''
        const idx = mLine.indexOf(name, m.index + m[0].indexOf(m[1]) + m[1].length)
        const isFn = /=>/.test(rest) || /=\s*(?:async\s+)?function\b/.test(rest)
        pushDef(name, isFn ? 'function' : m[1] === 'const' ? 'const' : 'variable', lineAbsStart + idx, rawLine)
        continue
      }
      // 5. class / object method `foo(...) {` or `async foo(...) {`
      if (
        (m =
          /^\s*(?:(?:public|private|protected|static|readonly|override|async|get|set)\s+)*([A-Za-z_$][A-Za-z0-9_$]*)\s*\([^)]*\)\s*(?::[^{]+)?\{/.exec(
            mLine
          ))
      ) {
        const name = m[1]
        if (!isKeyword(name, filePath) && name !== 'constructor') {
          const idx = mLine.indexOf(name)
          pushDef(name, 'method', lineAbsStart + idx, rawLine)
          continue
        }
      }
      // 6. object property function `foo: (...) =>`
      if ((m = /^\s*([A-Za-z_$][A-Za-z0-9_$]*)\s*:\s*(?:async\s+)?(?:\([^)]*\)|[A-Za-z_$][A-Za-z0-9_$]*)\s*=>/.exec(mLine))) {
        const name = m[1]
        if (!isKeyword(name, filePath)) {
          const idx = mLine.indexOf(name)
          pushDef(name, 'method', lineAbsStart + idx, rawLine)
        }
      }
    }
  }

  return out
}

export function extractLocalExports(text: string, filePath: string): ExportedSymbol[] {
  const lineStarts = buildLineStarts(text)
  const out: ExportedSymbol[] = []
  const seen = new Set<string>()

  const add = (sym: ExportedSymbol) => {
    if (!sym.name || seen.has(sym.name)) return
    seen.add(sym.name)
    out.push(sym)
  }

  if (isGoFile(filePath)) {
    for (const sym of parseDocumentSymbols(text, filePath)) {
      if (/^[A-Z]/.test(sym.name)) {
        add({ name: sym.name, kind: sym.kind, detail: sym.detail, line: sym.line, col: sym.col })
      }
    }
    return out
  }

  for (const slice of getScriptSlices(text, filePath)) {
    const rawLines = slice.text.split('\n')
    let relOffset = 0
    for (let i = 0; i < rawLines.length; i++) {
      const rawLine = rawLines[i]
      const absStart = slice.offset + relOffset
      relOffset += rawLine.length + 1
      const trimmed = rawLine.trim()
      if (trimmed.startsWith('//') || trimmed.startsWith('/*') || trimmed.startsWith('*')) continue

      const declM =
        /^\s*export\s+(?:default\s+)?(?:declare\s+)?(?:async\s+)?(function\*?|class|abstract\s+class|const|let|var|interface|type|enum)\s+([A-Za-z_$][A-Za-z0-9_$]*)/.exec(
          rawLine
        )
      if (declM) {
        const name = declM[2]
        const nameIdx = rawLine.indexOf(name, declM.index + declM[0].indexOf(declM[1]) + declM[1].length)
        const { line, col } = offsetToLineCol(lineStarts, absStart + nameIdx)
        const kw = declM[1]
        const kind = kw.startsWith('function')
          ? 'function'
          : kw.includes('class')
            ? 'class'
            : kw === 'interface' || kw === 'type' || kw === 'enum'
              ? 'type'
              : 'const'
        add({ name, kind, detail: truncateLine(rawLine, 90), line, col })
        continue
      }

      const defIdM = /^\s*export\s+default\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*;?\s*$/.exec(rawLine)
      if (defIdM && !JS_KEYWORDS.has(defIdM[1])) {
        const nameIdx = rawLine.indexOf(defIdM[1])
        const { line, col } = offsetToLineCol(lineStarts, absStart + nameIdx)
        add({ name: defIdM[1], kind: 'export', detail: truncateLine(rawLine, 90), line, col })
        continue
      }

      const cjsM = /^\s*(?:module\.)?exports\.([A-Za-z_$][A-Za-z0-9_$]*)\s*=/.exec(rawLine)
      if (cjsM) {
        const nameIdx = rawLine.indexOf(cjsM[1])
        const { line, col } = offsetToLineCol(lineStarts, absStart + nameIdx)
        add({ name: cjsM[1], kind: 'export', detail: truncateLine(rawLine, 90), line, col })
      }
    }

    const listRe = /\bexport\s*\{([^}]+)\}/g
    let lm: RegExpExecArray | null
    while ((lm = listRe.exec(slice.text)) !== null) {
      const inner = lm[1]
      const innerBase = slice.offset + lm.index + lm[0].indexOf('{') + 1
      const itemRe = /([A-Za-z_$][A-Za-z0-9_$]*)(?:\s+as\s+([A-Za-z_$][A-Za-z0-9_$]*))?/g
      let im: RegExpExecArray | null
      while ((im = itemRe.exec(inner)) !== null) {
        const orig = im[1]
        const exported = im[2] || orig
        if (exported === 'type' || exported === 'from') continue
        const pos = innerBase + (im[2] ? im.index + im[0].lastIndexOf(im[2]) : im.index + im[0].indexOf(im[1]))
        const { line, col } = offsetToLineCol(lineStarts, pos)
        add({ name: exported, kind: 'export', detail: `export { ${orig} }`, line, col })
      }
    }
  }

  return out
}

export function inspectCodePosition(text: string, filePath: string, pos: number): InspectedTarget | null {
  if (pos < 0 || pos > text.length) return null

  const imports = parseDocumentImports(text, filePath)

  // 1. Inside an import/require/src/href path string
  for (const imp of imports) {
    if (pos >= imp.rawStart && pos <= imp.rawEnd) {
      return {
        kind: 'import-path',
        specifier: imp.specifier,
        from: imp.rawStart,
        to: imp.rawEnd
      }
    }
  }

  // 2. On an imported symbol name inside `import { a, b as c } from '...'`
  for (const imp of imports) {
    if (imp.nameStart >= 0 && pos >= imp.nameStart && pos <= imp.nameEnd && imp.localName) {
      return {
        kind: 'import-symbol',
        localName: imp.localName,
        importedName: imp.importedName,
        specifier: imp.specifier,
        isDefault: imp.isDefault,
        from: imp.nameStart,
        to: imp.nameEnd
      }
    }
  }

  // 3. Check identifier under cursor (must not be inside comment or string literal)
  const masked = maskCommentsAndStrings(text)
  let probe = pos
  if (probe >= masked.length || !IDENT_CHAR_RE.test(masked[probe])) {
    if (probe > 0 && IDENT_CHAR_RE.test(masked[probe - 1])) {
      probe = probe - 1
    } else {
      return null
    }
  }

  let start = probe
  while (start > 0 && IDENT_CHAR_RE.test(masked[start - 1])) start--
  let end = probe + 1
  while (end < masked.length && IDENT_CHAR_RE.test(masked[end])) end++

  const symbol = masked.slice(start, end)
  if (!VALID_IDENT_RE.test(symbol) || isKeyword(symbol, filePath)) {
    return null
  }

  const lineStarts = buildLineStarts(text)
  const { line, col } = offsetToLineCol(lineStarts, start)

  const defs = parseDocumentSymbols(text, filePath)
  const matchedDef = defs.find((d) => d.start === start && d.end === end)
  if (matchedDef) {
    return {
      kind: 'definition',
      symbol,
      line: matchedDef.line,
      col: matchedDef.col,
      from: start,
      to: end
    }
  }

  return {
    kind: 'usage',
    symbol,
    line,
    col,
    from: start,
    to: end
  }
}

export function findLocalSymbolLocations(
  text: string,
  filePath: string,
  symbol: string
): { definitions: SymbolLocation[]; references: SymbolLocation[] } {
  const definitions: SymbolLocation[] = []
  const references: SymbolLocation[] = []
  if (!VALID_IDENT_RE.test(symbol) || !text.includes(symbol)) {
    return { definitions, references }
  }

  const defs = parseDocumentSymbols(text, filePath)
  const defKeySet = new Set<string>()
  const rawLines = text.split('\n')

  for (const d of defs) {
    if (d.name === symbol) {
      defKeySet.add(`${d.line}:${d.col}`)
      definitions.push({
        relPath: filePath,
        line: d.line,
        col: d.col,
        endCol: d.col + symbol.length,
        preview: truncateLine(rawLines[d.line - 1] || d.detail),
        kind: d.kind
      })
    }
  }

  const masked = maskCommentsAndStrings(text)
  const maskedLines = masked.split('\n')

  for (let idx = 0; idx < maskedLines.length; idx++) {
    const mLine = maskedLines[idx]
    if (!mLine.includes(symbol)) continue
    const trimmed = mLine.trim()
    if (trimmed.startsWith('import ') || trimmed.startsWith('import{') || trimmed.startsWith('import(')) {
      continue
    }

    let from = 0
    while (true) {
      const pos = mLine.indexOf(symbol, from)
      if (pos < 0) break
      const end = pos + symbol.length
      from = end

      if (pos > 0 && IDENT_CHAR_RE.test(mLine[pos - 1])) continue
      if (end < mLine.length && IDENT_CHAR_RE.test(mLine[end])) continue

      const lineNo = idx + 1
      const colNo = pos + 1
      if (defKeySet.has(`${lineNo}:${colNo}`)) continue

      const after = mLine.slice(end).trimStart()
      references.push({
        relPath: filePath,
        line: lineNo,
        col: colNo,
        endCol: end + 1,
        preview: truncateLine(rawLines[idx] || ''),
        kind: after.startsWith('(') ? 'call' : 'reference'
      })
    }
  }

  return { definitions, references }
}

function dirName(relPath: string): string {
  const idx = relPath.lastIndexOf('/')
  return idx >= 0 ? relPath.slice(0, idx) : ''
}

function sortSymbolLocations(locs: SymbolLocation[], currentRelPath: string): SymbolLocation[] {
  const curDir = dirName(currentRelPath)
  return [...locs].sort((a, b) => {
    const aCur = a.relPath === currentRelPath
    const bCur = b.relPath === currentRelPath
    if (aCur !== bCur) return aCur ? -1 : 1
    const aSameDir = dirName(a.relPath) === curDir
    const bSameDir = dirName(b.relPath) === curDir
    if (aSameDir !== bSameDir) return aSameDir ? -1 : 1
    if (a.relPath !== b.relPath) return a.relPath.localeCompare(b.relPath)
    if (a.line !== b.line) return a.line - b.line
    return a.col - b.col
  })
}

export function mergeDirtySearchResults(
  backend: SymbolSearchResult,
  dirtyFiles: Record<string, string>,
  symbol: string,
  currentRelPath: string
): SymbolSearchResult {
  const dirtyRepoPaths = new Set(Object.keys(dirtyFiles).filter((fp) => !isExternalFileKey(fp)))
  const defs = (backend.definitions || []).filter((d) => !dirtyRepoPaths.has(d.relPath))
  const refs = (backend.references || []).filter((r) => !dirtyRepoPaths.has(r.relPath))

  for (const relPath of dirtyRepoPaths) {
    const local = findLocalSymbolLocations(dirtyFiles[relPath], relPath, symbol)
    defs.push(...local.definitions)
    refs.push(...local.references)
  }

  return {
    definitions: sortSymbolLocations(defs, currentRelPath),
    references: sortSymbolLocations(refs, currentRelPath),
    truncated: Boolean(backend.truncated)
  }
}

export function detectImportContextAtCursor(
  text: string,
  pos: number
): ImportPathCursorContext | NamedImportCursorContext | null {
  const lineStart = text.lastIndexOf('\n', Math.max(0, pos - 1)) + 1
  const lineEndIdx = text.indexOf('\n', pos)
  const lineEnd = lineEndIdx >= 0 ? lineEndIdx : text.length
  const lineBefore = text.slice(lineStart, pos)
  const lineFull = text.slice(lineStart, lineEnd)

  // 1. Inside `from './...` or `import './...` or `require('./...` or `import('./...`
  const pathM = /(?:from\s+|import\s+|require\s*\(\s*|import\s*\(\s*)(['"])([^'"\n]*)$/.exec(lineBefore)
  if (pathM) {
    const prefix = pathM[2]
    if (prefix.startsWith('.') || prefix.startsWith('/') || prefix.startsWith('@/') || prefix.startsWith('~/')) {
      return {
        kind: 'import-path',
        prefix,
        from: pos - prefix.length,
        to: pos
      }
    }
  }

  // 2. Inside `import { ... | ... } from './xxx'` (single-line or multi-line up to 600 chars)
  const lookbackStart = Math.max(0, pos - 400)
  const lookaheadEnd = Math.min(text.length, pos + 400)
  const before = text.slice(lookbackStart, pos)
  const after = text.slice(pos, lookaheadEnd)

  const openBrace = before.lastIndexOf('{')
  const importKw = before.lastIndexOf('import')
  const closeBraceBefore = before.lastIndexOf('}')
  if (importKw >= 0 && openBrace > importKw && closeBraceBefore < openBrace) {
    const afterM = /^[^}]*\}\s*from\s*(['"])([^'"\n]+)\1/.exec(after)
    if (afterM) {
      const wordM = /([A-Za-z_$][A-Za-z0-9_$]*)$/.exec(lineBefore)
      const prefix = wordM ? wordM[1] : ''
      return {
        kind: 'named-import',
        specifier: afterM[2],
        prefix,
        from: pos - prefix.length,
        to: pos
      }
    }
  }

  // Unused variable guard
  void lineFull
  return null
}

export function extractDocumentWords(text: string, maxWords = 250): string[] {
  const masked = maskCommentsAndStrings(text)
  const seen = new Set<string>()
  const words: string[] = []
  const re = /\b[A-Za-z_$][A-Za-z0-9_$]{1,60}\b/g
  let m: RegExpExecArray | null
  while ((m = re.exec(masked)) !== null) {
    const w = m[0]
    if (seen.has(w)) continue
    seen.add(w)
    words.push(w)
    if (words.length >= maxWords) break
  }
  return words
}

export function getLanguageKeywords(filePath: string): string[] {
  if (isGoFile(filePath)) {
    return Array.from(GO_KEYWORDS)
  }
  const ext = getExt(filePath)
  if (['.js', '.jsx', '.mjs', '.cjs', '.ts', '.tsx', '.mts', '.vue'].includes(ext)) {
    return Array.from(JS_KEYWORDS)
  }
  return []
}
