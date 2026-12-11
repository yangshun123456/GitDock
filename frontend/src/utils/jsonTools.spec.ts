import { describe, expect, it } from 'vitest'
import {
  escapeJsonString,
  formatJson,
  jsonToGoStruct,
  jsonToTypeScript,
  minifyJson,
  sortJsonKeys,
  unescapeJsonString,
  validateJson
} from './jsonTools'

describe('jsonTools', () => {
  it('validates, formats, minifies, and sorts keys recursively', () => {
    const raw = '{"b":2,"a":{"d":4,"c":3}}'
    expect(validateJson(raw).valid).toBe(true)
    expect(formatJson(raw, 2)).toContain('\n  "b": 2')
    expect(minifyJson(formatJson(raw, 2))).toBe(raw)
    expect(sortJsonKeys(raw, 2)).toBe('{\n  "a": {\n    "c": 3,\n    "d": 4\n  },\n  "b": 2\n}')
  })

  it('escapes and unescapes JSON strings cleanly', () => {
    const raw = '{"name":"GitDock","ok":true}'
    const escaped = escapeJsonString(raw)
    expect(escaped).toBe('"{\\"name\\":\\"GitDock\\",\\"ok\\":true}"')
    expect(unescapeJsonString(escaped, 2)).toBe('{\n  "name": "GitDock",\n  "ok": true\n}')
  })

  it('generates TypeScript interfaces and Go structs from JSON', () => {
    const raw = '{"id":1,"score":9.5,"user":{"nick_name":"Alice"},"tags":["git","vue"]}'
    const ts = jsonToTypeScript(raw, 'Payload')
    expect(ts).toContain('export interface Payload')
    expect(ts).toContain('nick_name: string')
    expect(ts).toContain('tags: string[]')

    const go = jsonToGoStruct(raw, 'Payload')
    expect(go).toContain('type Payload struct')
    expect(go).toContain('Id int `json:"id"`')
    expect(go).toContain('Score float64 `json:"score"`')
    expect(go).toContain('NickName string `json:"nick_name"`')
  })

  it('reports invalid JSON error cleanly', () => {
    const res = validateJson('{"a": 1,}')
    expect(res.valid).toBe(false)
    expect(res.error.length).toBeGreaterThan(0)
  })
})
