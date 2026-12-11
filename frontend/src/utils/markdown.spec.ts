import { describe, expect, it } from 'vitest'
import { extractMarkdownImagePaths, renderMarkdownHtml, resolveMarkdownRelativePath } from './markdown'

describe('markdown renderer', () => {
  it('renders headings, lists, task lists, tables, and fenced code blocks', () => {
    const md = [
      '# 标题一',
      '',
      '- [x] 已完成任务',
      '- [ ] 待办任务',
      '',
      '| 列1 | 列2 |',
      '| --- | ---: |',
      '| **加粗** | `code` |',
      '',
      '```ts',
      'const x = 1 < 2',
      '```'
    ].join('\n')

    const html = renderMarkdownHtml(md)
    expect(html).toContain('<h1>标题一</h1>')
    expect(html).toContain('type="checkbox" disabled checked')
    expect(html).toContain('<table>')
    expect(html).toContain('<strong>加粗</strong>')
    expect(html).toContain('<code>code</code>')
    expect(html).toContain('const x = 1 &lt; 2')
  })

  it('escapes raw HTML and blocks javascript: URLs to prevent XSS', () => {
    const md = '<script>alert(1)</script> [click](javascript:alert(2))'
    const html = renderMarkdownHtml(md)
    expect(html).not.toContain('<script>')
    expect(html).toContain('&lt;script&gt;alert(1)&lt;/script&gt;')
    expect(html).not.toContain('javascript:')
  })

  it('resolves repo-relative image paths and renders resolved data URLs', () => {
    expect(resolveMarkdownRelativePath('docs/guide/readme.md', '../assets/logo.svg')).toBe('docs/assets/logo.svg')
    expect(resolveMarkdownRelativePath('README.md', '../../../etc/passwd')).toBeNull()
    expect(extractMarkdownImagePaths('![logo](./img/a.png) ![ext](https://example.com/b.png)', 'docs/index.md')).toEqual([
      'docs/img/a.png'
    ])

    const html = renderMarkdownHtml('![架构](./img/a.png)', 'docs/index.md', {
      'docs/img/a.png': 'data:image/png;base64,AAAA'
    })
    expect(html).toContain('<img src="data:image/png;base64,AAAA" alt="架构"')
  })
})
