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
