import { describe, expect, it } from 'vitest'
import { extractTerminalLinks } from './terminalLinks'

describe('extractTerminalLinks', () => {
  it('extracts Vite local and network URLs cleanly', () => {
    expect(extractTerminalLinks('  ➜  Local:   http://localhost:5173/')).toEqual([
      { url: 'http://localhost:5173/', startIndex: 14, endIndex: 36 }
    ])
    expect(extractTerminalLinks('  ➜  Network: http://192.168.2.1:5173/')).toEqual([
      { url: 'http://192.168.2.1:5173/', startIndex: 14, endIndex: 38 }
    ])
    expect(extractTerminalLinks('  ➜  Network: http://172.16.31.157:5173/')).toEqual([
      { url: 'http://172.16.31.157:5173/', startIndex: 14, endIndex: 40 }
    ])
  })

  it('strips trailing punctuation while preserving balanced parentheses and query strings', () => {
    const line = 'See (https://example.com/docs?a=1&b=2#top), and "http://127.0.0.1:8080/api".'
    expect(extractTerminalLinks(line)).toEqual([
      { url: 'https://example.com/docs?a=1&b=2#top', startIndex: 5, endIndex: 41 },
      { url: 'http://127.0.0.1:8080/api', startIndex: 49, endIndex: 74 }
    ])

    const wiki = 'Link: https://en.wikipedia.org/wiki/Type_(biology).'
    expect(extractTerminalLinks(wiki)).toEqual([
      { url: 'https://en.wikipedia.org/wiki/Type_(biology)', startIndex: 6, endIndex: 50 }
    ])
  })

  it('supports IPv6 URLs and ignores non-http text', () => {
    expect(extractTerminalLinks('Listening on http://[::1]:3000/app')).toEqual([
      { url: 'http://[::1]:3000/app', startIndex: 13, endIndex: 34 }
    ])
    expect(extractTerminalLinks('press h + enter to show help')).toEqual([])
  })
})
