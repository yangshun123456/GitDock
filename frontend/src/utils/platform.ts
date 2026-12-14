export function isMacPlatform(hostOS?: string): boolean {
  if (hostOS) {
    return hostOS === 'darwin'
  }
  if (typeof navigator !== 'undefined') {
    return /Mac|iPhone|iPad|iPod/i.test(navigator.platform || navigator.userAgent)
  }
  return false
}

export function modKeyLabel(hostOS?: string): '⌘' | 'Ctrl' {
  return isMacPlatform(hostOS) ? '⌘' : 'Ctrl'
}

export function isModPressed(e: KeyboardEvent, hostOS?: string): boolean {
  return isMacPlatform(hostOS) ? e.metaKey : e.ctrlKey
}

export function isProjectSearchShortcut(e: KeyboardEvent, hostOS?: string): boolean {
  const isKeyH = e.code === 'KeyH' || e.key.toLowerCase() === 'h'
  if (!isKeyH || e.altKey || e.shiftKey) return false
  if (e.ctrlKey && !e.metaKey) return true
  if (isMacPlatform(hostOS) && e.metaKey && !e.ctrlKey) return true
  return false
}

export function isCopyRelPathShortcut(e: KeyboardEvent, hostOS?: string): boolean {
  const isKeyC = e.code === 'KeyC' || e.key.toLowerCase() === 'c'
  if (!isKeyC) return false
  if (e.ctrlKey && e.altKey && e.metaKey && !e.shiftKey) {
    return true
  }
  if (!isMacPlatform(hostOS) && e.ctrlKey && e.altKey && e.shiftKey && !e.metaKey) {
    return true
  }
  return false
}
