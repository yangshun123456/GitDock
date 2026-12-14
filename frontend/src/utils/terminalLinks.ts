export interface TerminalLinkMatch {
  url: string
  startIndex: number
  endIndex: number
}

const URL_REGEX = /https?:\/\/[^\s"'<>`]+/gi
const TRAILING_PUNCT_RE = /[.,;:!?'"`>\]}]+$/

function trimTrailingUrlPunctuation(raw: string): string {
  let out = raw
  while (out.length > 0) {
    if (out.endsWith(')')) {
      const opens = (out.match(/\(/g) || []).length
      const closes = (out.match(/\)/g) || []).length
      if (closes > opens) {
        out = out.slice(0, -1)
        continue
      }
      break
    }
    const stripped = out.replace(TRAILING_PUNCT_RE, '')
    if (stripped.length === out.length) break
    out = stripped
  }
  return out
}

export function extractTerminalLinks(lineText: string): TerminalLinkMatch[] {
  if (!lineText || (!lineText.includes('http://') && !lineText.includes('https://') && !lineText.includes('HTTP://') && !lineText.includes('HTTPS://'))) {
    return []
  }
  const results: TerminalLinkMatch[] = []
  URL_REGEX.lastIndex = 0
  let match: RegExpExecArray | null
  while ((match = URL_REGEX.exec(lineText)) !== null) {
    const cleaned = trimTrailingUrlPunctuation(match[0])
    if (cleaned.length <= 'http://'.length) continue
    results.push({
      url: cleaned,
      startIndex: match.index,
      endIndex: match.index + cleaned.length
    })
  }
  return results
}
