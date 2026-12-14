<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Terminal, type ILink } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import * as api from '../api/wails'
import { useTerminalStore } from '../stores/terminal'
import { useWorkspaceStore } from '../stores/workspace'
import { extractTerminalLinks } from '../utils/terminalLinks'

const props = defineProps<{
  sessionId: string
  visible: boolean
}>()

const ws = useWorkspaceStore()
const termStore = useTerminalStore()
const containerRef = ref<HTMLElement | null>(null)

let xterm: Terminal | null = null
let fitAddon: FitAddon | null = null
let resizeObserver: ResizeObserver | null = null
let unsubOutput: (() => void) | null = null

function termTheme() {
  if (ws.theme === 'light') {
    return {
      background: '#f4f6f9',
      foreground: '#1f2430',
      cursor: '#0e8b9c',
      selectionBackground: 'rgba(37, 99, 235, 0.22)'
    }
  }
  return {
    background: '#111318',
    foreground: '#e6eaf2',
    cursor: '#3fb6c6',
    selectionBackground: 'rgba(76, 139, 245, 0.28)'
  }
}

function fitAndSync() {
  if (!props.visible || !xterm || !fitAddon || !containerRef.value) return
  if (containerRef.value.clientWidth <= 0 || containerRef.value.clientHeight <= 0) return
  try {
    fitAddon.fit()
    void termStore.resizeSession(props.sessionId, xterm.cols, xterm.rows)
  } catch {
    // Ignore transient layout sizing error
  }
}

function clearBuffer() {
  xterm?.clear()
}

defineExpose({ clearBuffer })

onMounted(() => {
  if (!containerRef.value) return
  xterm = new Terminal({
    cursorBlink: true,
    fontSize: 14,
    lineHeight: 1.45,
    fontFamily: 'ui-monospace, SFMono-Regular, "SF Mono", Menlo, Consolas, monospace',
    theme: termTheme(),
    scrollback: 5000
  })
  fitAddon = new FitAddon()
  xterm.loadAddon(fitAddon)
  xterm.open(containerRef.value)

  xterm.registerLinkProvider({
    provideLinks(bufferLineNumber, callback) {
      if (!xterm) {
        callback(undefined)
        return
      }
      const line = xterm.buffer.active.getLine(bufferLineNumber - 1)
      if (!line) {
        callback(undefined)
        return
      }
      // Build exact text -> 1-based cell column map so CJK/wide chars align properly
      let text = ''
      const charToCol: number[] = []
      const len = line.length
      for (let x = 0; x < len; x++) {
        const cell = line.getCell(x)
        if (!cell) continue
        const width = cell.getWidth()
        if (width === 0) continue
        const chars = cell.getChars() || ' '
        for (let i = 0; i < chars.length; i++) {
          charToCol.push(x + 1)
        }
        text += chars
      }
      const matches = extractTerminalLinks(text)
      if (matches.length === 0) {
        callback(undefined)
        return
      }
      const links: ILink[] = matches.map((m) => {
        const startX = charToCol[m.startIndex] ?? m.startIndex + 1
        const endX = charToCol[m.endIndex - 1] ?? m.endIndex
        return {
          text: m.url,
          range: {
            start: { x: startX, y: bufferLineNumber },
            end: { x: endX, y: bufferLineNumber }
          },
          decorations: {
            pointerCursor: true,
            underline: true
          },
          activate(_event, linkText) {
            api.openExternalUrl(linkText)
          }
        }
      })
      callback(links)
    }
  })

  xterm.onData((data) => {
    void termStore.writeInput(props.sessionId, data)
  })

  unsubOutput = termStore.registerOutputHandler(props.sessionId, (chunk) => {
    xterm?.write(chunk)
  })

  resizeObserver = new ResizeObserver(() => {
    fitAndSync()
  })
  resizeObserver.observe(containerRef.value)

  void nextTick(() => {
    fitAndSync()
    if (props.visible) xterm?.focus()
  })
})

watch(
  () => props.visible,
  (vis) => {
    if (vis) {
      void nextTick(() => {
        fitAndSync()
        xterm?.focus()
      })
    }
  }
)

watch(
  () => ws.theme,
  () => {
    if (xterm) {
      xterm.options.theme = termTheme()
    }
  }
)

onBeforeUnmount(() => {
  unsubOutput?.()
  resizeObserver?.disconnect()
  xterm?.dispose()
  xterm = null
  fitAddon = null
})
</script>

<template>
  <div ref="containerRef" class="w-full h-full px-3 py-2 overflow-hidden" />
</template>
