import { describe, expect, it } from 'vitest'
import {
  extractLocalExports,
  findLocalSymbolLocations,
  inspectCodePosition,
  mergeDirtySearchResults,
  parseDocumentImports,
  parseDocumentSymbols
} from './codeIntel'

describe('codeIntel static analyzer', () => {
  it('parses single-line, multi-line, alias, require, dynamic, HTML and CSS imports', () => {
    const js = `import { bestHand, compareHands as cmp } from './holdem-core.js'
import {
  alpha,
  beta as b2
} from './multi'
import App from './App.vue'
import * as api from '../api/wails'
import './style.css'
const legacy = require('./legacy')
const lazy = () => import('./lazy.js')
`
    const imports = parseDocumentImports(js, 'src/holdem.js')
    const specifiers = imports.map((i) => i.specifier)
    expect(specifiers).toContain('./holdem-core.js')
    expect(specifiers).toContain('./multi')
    expect(specifiers).toContain('./App.vue')
    expect(specifiers).toContain('../api/wails')
    expect(specifiers).toContain('./style.css')
    expect(specifiers).toContain('./legacy')
    expect(specifiers).toContain('./lazy.js')

    const aliased = imports.find((i) => i.localName === 'cmp')
    expect(aliased).toBeTruthy()
    expect(aliased?.importedName).toBe('compareHands')
    expect(aliased?.specifier).toBe('./holdem-core.js')

    const multiAlias = imports.find((i) => i.localName === 'b2')
    expect(multiAlias?.importedName).toBe('beta')
    expect(multiAlias?.specifier).toBe('./multi')

    const defImp = imports.find((i) => i.localName === 'App')
    expect(defImp?.isDefault).toBe(true)

    const htmlImports = parseDocumentImports(
      `<link rel="stylesheet" href="./holdem.css" />\n<script type="module" src="./holdem.js"></script>`,
      'holdem.html'
    )
    expect(htmlImports.map((i) => i.specifier)).toEqual(['./holdem.css', './holdem.js'])

    const cssImports = parseDocumentImports(`@import './base.css';\nbody { background: url('./bg.svg'); }`, 'style.css')
    expect(cssImports.map((i) => i.specifier)).toContain('./base.css')
  })

  it('extracts JS/TS, Vue SFC (real file lines), and Go symbol definitions', () => {
    const js = `const money = amount => Number(amount)
const nextSeat = (from, predicate) => {
  return from
}
export async function saveStats() {}
class Deck {
  shuffleCards() {
    return []
  }
}
`
    const syms = parseDocumentSymbols(js, 'holdem.js')
    const map = Object.fromEntries(syms.map((s) => [s.name, s]))
    expect(map.money?.line).toBe(1)
    expect(map.money?.kind).toBe('function')
    expect(map.nextSeat?.line).toBe(2)
    expect(map.nextSeat?.kind).toBe('function')
    expect(map.saveStats?.line).toBe(5)
    expect(map.Deck?.line).toBe(6)
    expect(map.Deck?.kind).toBe('class')
    expect(map.shuffleCards?.line).toBe(7)
    expect(map.shuffleCards?.kind).toBe('method')

    const vue = `<template>
  <div>
    <span>ok</span>
  </div>
</template>
<script setup lang="ts">
export interface Props {
  title: string
}
function handleSave() {
  return true
}
</script>
`
    const vueSyms = parseDocumentSymbols(vue, 'Editor.vue')
    expect(vueSyms.find((s) => s.name === 'Props')?.line).toBe(7)
    expect(vueSyms.find((s) => s.name === 'handleSave')?.line).toBe(10)

    const vueExports = extractLocalExports(vue, 'Editor.vue')
    expect(vueExports.find((e) => e.name === 'Props')?.line).toBe(7)

    const goCode = `package main

type Config struct {}

func (a *App) ReadTextFile(path string) string {
  return path
}
`
    const goSyms = parseDocumentSymbols(goCode, 'app.go')
    expect(goSyms.find((s) => s.name === 'Config')?.line).toBe(3)
    expect(goSyms.find((s) => s.name === 'ReadTextFile')?.line).toBe(5)
  })

  it('inspects import-path, import-symbol, definition, usage, and ignores keywords/comments', () => {
    const js = `import { bestHand, compareHands as cmp } from './holdem-core.js'
// comment mentioning nextSeat
const nextSeat = (from) => from + 1
const idx = nextSeat(0)
const score = cmp(a, b)
return idx
`
    const pathPos = js.indexOf('holdem-core')
    expect(inspectCodePosition(js, 'holdem.js', pathPos)).toMatchObject({
      kind: 'import-path',
      specifier: './holdem-core.js'
    })

    const impSymPos = js.indexOf('cmp')
    expect(inspectCodePosition(js, 'holdem.js', impSymPos)).toMatchObject({
      kind: 'import-symbol',
      localName: 'cmp',
      importedName: 'compareHands',
      specifier: './holdem-core.js'
    })

    const commentPos = js.indexOf('nextSeat')
    expect(inspectCodePosition(js, 'holdem.js', commentPos)).toBeNull()

    const defPos = js.indexOf('const nextSeat') + 'const '.length + 2
    expect(inspectCodePosition(js, 'holdem.js', defPos)).toMatchObject({
      kind: 'definition',
      symbol: 'nextSeat',
      line: 3
    })

    const usagePos = js.indexOf('nextSeat(0)') + 2
    expect(inspectCodePosition(js, 'holdem.js', usagePos)).toMatchObject({
      kind: 'usage',
      symbol: 'nextSeat',
      line: 4
    })

    const kwPos = js.indexOf('return idx') + 1
    expect(inspectCodePosition(js, 'holdem.js', kwPos)).toBeNull()
  })

  it('merges unsaved dirtyFiles over stale backend search results and keeps current file first', () => {
    const backend = {
      definitions: [
        { relPath: 'core.js', line: 1, col: 17, endCol: 25, preview: 'export function oldPos() {}', kind: 'function' }
      ],
      references: [
        { relPath: 'other.js', line: 10, col: 3, endCol: 11, preview: 'oldPos()', kind: 'call' },
        { relPath: 'holdem.js', line: 2, col: 1, endCol: 9, preview: 'oldPos()', kind: 'call' }
      ],
      truncated: false
    }
    const dirtyFiles: Record<string, string> = {
      'core.js': `\n\nexport function oldPos() { return 42 }\n`,
      'holdem.js': `const a = 1\nconst b = 2\nconst c = oldPos()\n`
    }

    const merged = mergeDirtySearchResults(backend, dirtyFiles, 'oldPos', 'holdem.js')
    expect(merged.definitions).toHaveLength(1)
    expect(merged.definitions[0].relPath).toBe('core.js')
    expect(merged.definitions[0].line).toBe(3)

    expect(merged.references[0].relPath).toBe('holdem.js')
    expect(merged.references[0].line).toBe(3)
    expect(merged.references.some((r) => r.relPath === 'other.js' && r.line === 10)).toBe(true)

    const local = findLocalSymbolLocations(dirtyFiles['holdem.js'], 'holdem.js', 'oldPos')
    expect(local.references).toHaveLength(1)
    expect(local.references[0].line).toBe(3)
  })
})
