export interface FileIconSpec {
  kind: 'go' | 'vue' | 'ts' | 'js' | 'json' | 'md' | 'css' | 'html' | 'yaml' | 'svg' | 'image' | 'git' | 'sum' | 'text'
  color: string
  badge: string
  pillBg: string
  pillFg: string
}

export function getFileIconSpec(fileName: string): FileIconSpec {
  const lower = fileName.toLowerCase()
  if (lower === '.gitignore' || lower === '.gitattributes' || lower === '.gitmodules') {
    return { kind: 'git', color: '#8b94a6', badge: '⊘', pillBg: 'rgba(139,148,166,0.22)', pillFg: '#c3cad8' }
  }
  if (lower === 'go.mod') {
    return { kind: 'sum', color: '#e07b53', badge: '<>', pillBg: 'rgba(224,123,83,0.22)', pillFg: '#f5a584' }
  }
  if (lower === 'go.sum' || lower.endsWith('.lock') || lower === 'pnpm-lock.yaml') {
    return { kind: 'sum', color: '#8b94a6', badge: '≡', pillBg: 'rgba(139,148,166,0.22)', pillFg: '#c3cad8' }
  }
  if (lower.endsWith('.go')) {
    return { kind: 'go', color: '#47b2e0', badge: 'Go', pillBg: '#38bdf8', pillFg: '#0f172a' }
  }
  if (lower.endsWith('.vue')) {
    return { kind: 'vue', color: '#41b883', badge: 'V', pillBg: '#41b883', pillFg: '#0f172a' }
  }
  if (lower.endsWith('.ts') || lower.endsWith('.tsx') || lower.endsWith('.mts')) {
    return { kind: 'ts', color: '#3b82f6', badge: 'TS', pillBg: '#3b82f6', pillFg: '#ffffff' }
  }
  if (lower.endsWith('.js') || lower.endsWith('.jsx') || lower.endsWith('.mjs') || lower.endsWith('.cjs')) {
    return { kind: 'js', color: '#eab308', badge: 'JS', pillBg: '#f5c542', pillFg: '#1a1d24' }
  }
  if (lower.endsWith('.json')) {
    return { kind: 'json', color: '#a855f7', badge: '{}', pillBg: 'rgba(168,85,247,0.25)', pillFg: '#d8b4fe' }
  }
  if (lower.endsWith('.md') || lower.endsWith('.markdown')) {
    return { kind: 'md', color: '#60a5fa', badge: 'M', pillBg: 'rgba(96,165,250,0.24)', pillFg: '#93c5fd' }
  }
  if (lower.endsWith('.css') || lower.endsWith('.scss') || lower.endsWith('.less')) {
    return { kind: 'css', color: '#38bdf8', badge: '#', pillBg: '#0ea5e9', pillFg: '#ffffff' }
  }
  if (lower.endsWith('.html') || lower.endsWith('.htm')) {
    return { kind: 'html', color: '#f97316', badge: '<>', pillBg: '#ea580c', pillFg: '#ffffff' }
  }
  if (lower.endsWith('.yml') || lower.endsWith('.yaml')) {
    return { kind: 'yaml', color: '#f43f5e', badge: 'Y', pillBg: 'rgba(244,63,94,0.24)', pillFg: '#fda4af' }
  }
  if (lower.endsWith('.svg')) {
    return { kind: 'svg', color: '#fb923c', badge: 'SVG', pillBg: 'rgba(251,146,60,0.24)', pillFg: '#fdba74' }
  }
  if (
    lower.endsWith('.png') ||
    lower.endsWith('.jpg') ||
    lower.endsWith('.jpeg') ||
    lower.endsWith('.gif') ||
    lower.endsWith('.webp') ||
    lower.endsWith('.bmp') ||
    lower.endsWith('.ico') ||
    lower.endsWith('.avif')
  ) {
    return { kind: 'image', color: '#c084fc', badge: 'IMG', pillBg: 'rgba(192,132,252,0.24)', pillFg: '#e9d5ff' }
  }
  return { kind: 'text', color: '#8b94a6', badge: '≡', pillBg: 'rgba(139,148,166,0.2)', pillFg: '#cbd5e1' }
}
