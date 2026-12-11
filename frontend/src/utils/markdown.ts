// Lightweight, XSS-safe GFM Markdown renderer tailored for GitDock's dark/light themes.

function escapeHtml(raw: string): string {
  return raw
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

function isSafeLinkHref(href: string): boolean {
  const trimmed = href.trim().toLowerCase()
  return (
    trimmed.startsWith('http://') ||
    trimmed.startsWith('https://') ||
    trimmed.startsWith('mailto:') ||
    trimmed.startsWith('#')
  )
}

function isExternalOrDataUrl(src: string): boolean {
  const trimmed = src.trim().toLowerCase()
  return trimmed.startsWith('http://') || trimmed.startsWith('https://') || trimmed.startsWith('data:image/')
}

/**
 * Resolves a relative image path written inside a markdown file into a clean repo-relative POSIX path.
 * Returns null for external URLs, data URLs, or paths escaping the repo root.
 */
export function resolveMarkdownRelativePath(currentMdPath: string, rawSrc: string): string | null {
  const cleanedSrc = rawSrc.trim().split(/[?#]/)[0]
  if (!cleanedSrc || isExternalOrDataUrl(cleanedSrc) || cleanedSrc.startsWith('//')) {
    return null
  }
  const baseDir = currentMdPath.includes('/') ? currentMdPath.slice(0, currentMdPath.lastIndexOf('/')) : ''
  const combined = cleanedSrc.startsWith('/') ? cleanedSrc.slice(1) : baseDir ? `${baseDir}/${cleanedSrc}` : cleanedSrc
  const parts = combined.split('/')
  const stack: string[] = []
  for (const part of parts) {
    if (!part || part === '.') continue
    if (part === '..') {
      if (stack.length === 0) return null
      stack.pop()
    } else {
      stack.push(part)
    }
  }
  return stack.length > 0 ? stack.join('/') : null
}

/**
 * Extracts unique repo-relative image paths referenced via `![alt](src)` inside Markdown.
 */
export function extractMarkdownImagePaths(markdown: string, currentMdPath: string): string[] {
  const seen = new Set<string>()
  const re = /!\[[^\]]*\]\(([^)\s]+)(?:\s+"[^"]*")?\)/g
  let m: RegExpExecArray | null
  while ((m = re.exec(markdown)) !== null) {
    const resolved = resolveMarkdownRelativePath(currentMdPath, m[1])
    if (resolved) seen.add(resolved)
  }
  return Array.from(seen)
}

function renderInline(text: string, currentMdPath: string, imageMap: Record<string, string>): string {
  const tokens: string[] = []
  const stash = (html: string) => {
    const idx = tokens.length
    tokens.push(html)
    return `\x00TOK${idx}\x00`
  }

  // 1. Inline code spans (escape content & protect from further inline rules)
  let s = text.replace(/`([^`\n]+)`/g, (_, code: string) => stash(`<code>${escapeHtml(code)}</code>`))

  // 2. Images ![alt](src)
  s = s.replace(/!\[([^\]]*)\]\(([^)\s]+)(?:\s+"([^"]*)")?\)/g, (_, alt: string, rawSrc: string, title?: string) => {
    const safeAlt = escapeHtml(alt)
    const safeTitle = title ? ` title="${escapeHtml(title)}"` : ''
    let finalSrc = ''
    if (isExternalOrDataUrl(rawSrc)) {
      finalSrc = rawSrc.trim()
    } else {
      const rel = resolveMarkdownRelativePath(currentMdPath, rawSrc)
      if (rel && imageMap[rel]) {
        finalSrc = imageMap[rel]
      }
    }
    if (!finalSrc) {
      return stash(`<span class="md-missing-img">[图片: ${safeAlt || escapeHtml(rawSrc)}]</span>`)
    }
    return stash(`<img src="${escapeHtml(finalSrc)}" alt="${safeAlt}"${safeTitle} loading="lazy" />`)
  })

  // 3. Links [text](href)
  s = s.replace(/\[([^\]]+)\]\(([^)\s]+)(?:\s+"([^"]*)")?\)/g, (_, label: string, href: string, title?: string) => {
    const safeLabel = escapeHtml(label)
    if (!isSafeLinkHref(href)) {
      return stash(safeLabel)
    }
    const safeTitle = title ? ` title="${escapeHtml(title)}"` : ''
    return stash(
      `<a href="${escapeHtml(href.trim())}" target="_blank" rel="noopener noreferrer"${safeTitle}>${safeLabel}</a>`
    )
  })

  // Escape remaining raw HTML
  s = escapeHtml(s)

  // 4. Bold, Italic, Strikethrough
  s = s.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>')
  s = s.replace(/__([^_]+)__/g, '<strong>$1</strong>')
  s = s.replace(/~~([^~]+)~~/g, '<del>$1</del>')
  s = s.replace(/(^|[^*])\*([^*\n]+)\*/g, '$1<em>$2</em>')

  // Restore stashed HTML tokens
  return s.replace(/\x00TOK(\d+)\x00/g, (_, idxStr: string) => tokens[Number(idxStr)] ?? '')
}

function isTableSeparator(line: string): boolean {
  const trimmed = line.trim()
  if (!trimmed.includes('|') || !trimmed.includes('-')) return false
  return /^\|?(\s*:?-{3,}:?\s*\|)+\s*:?-{3,}:?\s*\|?$/.test(trimmed)
}

function splitTableCells(line: string): string[] {
  const trimmed = line.trim().replace(/^\|/, '').replace(/\|$/, '')
  return trimmed.split('|').map((c) => c.trim())
}

function parseTableAlignments(sepLine: string): Array<'left' | 'center' | 'right'> {
  return splitTableCells(sepLine).map((cell) => {
    const left = cell.startsWith(':')
    const right = cell.endsWith(':')
    if (left && right) return 'center'
    if (right) return 'right'
    return 'left'
  })
}

export function renderMarkdownHtml(
  markdown: string,
  currentMdPath = '',
  imageMap: Record<string, string> = {}
): string {
  const lines = markdown.replace(/\r\n/g, '\n').split('\n')
  const out: string[] = []
  let i = 0

  while (i < lines.length) {
    const line = lines[i]
    const trimmed = line.trim()

    // Blank line
    if (!trimmed) {
      i++
      continue
    }

    // Fenced code block ```lang
    const fenceMatch = /^(`{3,}|~{3,})\s*([^\s`~]*)\s*$/.exec(trimmed)
    if (fenceMatch) {
      const fence = fenceMatch[1]
      const lang = fenceMatch[2] || ''
      const codeLines: string[] = []
      i++
      while (i < lines.length && !lines[i].trim().startsWith(fence)) {
        codeLines.push(lines[i])
        i++
      }
      if (i < lines.length) i++
      const langBadge = lang ? `<div class="md-code-lang">${escapeHtml(lang)}</div>` : ''
      out.push(`<div class="md-code-block">${langBadge}<pre><code>${escapeHtml(codeLines.join('\n'))}</code></pre></div>`)
      continue
    }

    // ATX Headings # .. ######
    const headingMatch = /^(#{1,6})\s+(.+?)\s*#*$/.exec(trimmed)
    if (headingMatch) {
      const level = headingMatch[1].length
      out.push(`<h${level}>${renderInline(headingMatch[2], currentMdPath, imageMap)}</h${level}>`)
      i++
      continue
    }

    // Horizontal rule
    if (/^(-{3,}|\*{3,}|_{3,})$/.test(trimmed)) {
      out.push('<hr />')
      i++
      continue
    }

    // GFM Table
    if (trimmed.includes('|') && i + 1 < lines.length && isTableSeparator(lines[i + 1])) {
      const headers = splitTableCells(lines[i])
      const aligns = parseTableAlignments(lines[i + 1])
      i += 2
      const rows: string[][] = []
      while (i < lines.length && lines[i].trim() && lines[i].includes('|')) {
        rows.push(splitTableCells(lines[i]))
        i++
      }
      const thHtml = headers
        .map((h, idx) => `<th style="text-align:${aligns[idx] || 'left'}">${renderInline(h, currentMdPath, imageMap)}</th>`)
        .join('')
      const bodyHtml = rows
        .map(
          (r) =>
            `<tr>${headers
              .map(
                (_, idx) =>
                  `<td style="text-align:${aligns[idx] || 'left'}">${renderInline(r[idx] || '', currentMdPath, imageMap)}</td>`
              )
              .join('')}</tr>`
        )
        .join('')
      out.push(`<div class="md-table-wrap"><table><thead><tr>${thHtml}</tr></thead><tbody>${bodyHtml}</tbody></table></div>`)
      continue
    }

    // Blockquote
    if (trimmed.startsWith('>')) {
      const quoteLines: string[] = []
      while (i < lines.length && lines[i].trim().startsWith('>')) {
        quoteLines.push(lines[i].trim().replace(/^>\s?/, ''))
        i++
      }
      out.push(`<blockquote>${renderMarkdownHtml(quoteLines.join('\n'), currentMdPath, imageMap)}</blockquote>`)
      continue
    }

    // Unordered / Task List
    if (/^[-*+]\s+/.test(trimmed)) {
      const items: string[] = []
      while (i < lines.length && /^\s*[-*+]\s+/.test(lines[i])) {
        const itemText = lines[i].replace(/^\s*[-*+]\s+/, '')
        const taskMatch = /^\[( |x|X)\]\s+(.*)$/.exec(itemText)
        if (taskMatch) {
          const checked = taskMatch[1].toLowerCase() === 'x'
          items.push(
            `<li class="md-task-item"><input type="checkbox" disabled ${checked ? 'checked' : ''} /><span>${renderInline(taskMatch[2], currentMdPath, imageMap)}</span></li>`
          )
        } else {
          items.push(`<li>${renderInline(itemText, currentMdPath, imageMap)}</li>`)
        }
        i++
      }
      out.push(`<ul>${items.join('')}</ul>`)
      continue
    }

    // Ordered List
    if (/^\d+\.\s+/.test(trimmed)) {
      const items: string[] = []
      while (i < lines.length && /^\s*\d+\.\s+/.test(lines[i])) {
        const itemText = lines[i].replace(/^\s*\d+\.\s+/, '')
        items.push(`<li>${renderInline(itemText, currentMdPath, imageMap)}</li>`)
        i++
      }
      out.push(`<ol>${items.join('')}</ol>`)
      continue
    }

    // Paragraph (coalesce contiguous non-special lines)
    const paraLines: string[] = []
    while (
      i < lines.length &&
      lines[i].trim() !== '' &&
      !/^(`{3,}|~{3,})/.test(lines[i].trim()) &&
      !/^#{1,6}\s+/.test(lines[i].trim()) &&
      !/^(-{3,}|\*{3,}|_{3,})$/.test(lines[i].trim()) &&
      !lines[i].trim().startsWith('>') &&
      !/^[-*+]\s+/.test(lines[i].trim()) &&
      !/^\d+\.\s+/.test(lines[i].trim())
    ) {
      if (lines[i].includes('|') && i + 1 < lines.length && isTableSeparator(lines[i + 1])) {
        break
      }
      paraLines.push(lines[i].trim())
      i++
    }
    out.push(`<p>${paraLines.map((p) => renderInline(p, currentMdPath, imageMap)).join('<br />')}</p>`)
  }

  return out.join('\n')
}
