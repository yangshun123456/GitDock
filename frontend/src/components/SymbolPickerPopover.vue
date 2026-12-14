<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import type { SymbolLocation } from '../api/wails'
import { getFileIconSpec } from '../utils/fileIcons'

const props = defineProps<{
  visible: boolean
  title: string
  subtitle?: string
  items: SymbolLocation[]
  anchorX: number
  anchorY: number
  anchorTop?: number
  currentFile: string
  symbol: string
}>()

const emit = defineEmits<{
  (e: 'select', item: SymbolLocation): void
  (e: 'close'): void
}>()

const popoverRef = ref<HTMLElement | null>(null)
const listRef = ref<HTMLElement | null>(null)
const activeIndex = ref(0)
const measuredHeight = ref<number | null>(null)

const POPOVER_W = 540
const POPOVER_MAX_H = 340

const positionStyle = computed(() => {
  const vw = typeof window !== 'undefined' ? window.innerWidth : 1280
  const vh = typeof window !== 'undefined' ? window.innerHeight : 800
  const width = Math.min(POPOVER_W, Math.max(320, vw - 24))
  let left = props.anchorX
  if (left + width > vw - 12) {
    left = Math.max(12, vw - width - 12)
  }
  if (left < 12) left = 12

  const estimatedH = Math.min(POPOVER_MAX_H, 44 + Math.max(1, props.items.length) * 48)
  const height = measuredHeight.value ?? estimatedH
  const lineBottom = props.anchorY
  const lineTop = props.anchorTop ?? lineBottom - 20

  const spaceBelow = vh - lineBottom - 12
  const spaceAbove = lineTop - 12

  let top: number
  if (spaceBelow >= height + 6 || spaceBelow >= spaceAbove) {
    top = Math.min(lineBottom + 6, Math.max(12, vh - height - 12))
  } else {
    top = Math.max(12, lineTop - height - 6)
  }

  return {
    left: `${Math.round(left)}px`,
    top: `${Math.round(top)}px`,
    width: `${width}px`
  }
})

function kindLabel(kind: string): string {
  switch (kind) {
    case 'function':
      return '函数'
    case 'method':
      return '方法'
    case 'class':
      return '类'
    case 'type':
      return '类型'
    case 'const':
    case 'variable':
      return '变量'
    case 'call':
      return '调用'
    default:
      return '引用'
  }
}

function splitPreview(preview: string, symbol: string): Array<{ text: string; hit: boolean }> {
  if (!symbol || !preview) return [{ text: preview, hit: false }]
  const out: Array<{ text: string; hit: boolean }> = []
  let idx = 0
  while (idx < preview.length) {
    const pos = preview.indexOf(symbol, idx)
    if (pos < 0) {
      out.push({ text: preview.slice(idx), hit: false })
      break
    }
    const beforeOk = pos === 0 || !/[A-Za-z0-9_$]/.test(preview[pos - 1])
    const end = pos + symbol.length
    const afterOk = end >= preview.length || !/[A-Za-z0-9_$]/.test(preview[end])
    if (beforeOk && afterOk) {
      if (pos > idx) out.push({ text: preview.slice(idx, pos), hit: false })
      out.push({ text: symbol, hit: true })
      idx = end
    } else {
      out.push({ text: preview.slice(idx, pos + 1), hit: false })
      idx = pos + 1
    }
  }
  return out
}

function scrollActiveIntoView() {
  nextTick(() => {
    const el = listRef.value?.querySelector(`[data-sym-idx="${activeIndex.value}"]`) as HTMLElement | null
    el?.scrollIntoView({ block: 'nearest' })
  })
}

function onKeyDown(ev: KeyboardEvent) {
  if (!props.visible) return
  if (ev.key === 'Escape') {
    ev.preventDefault()
    ev.stopPropagation()
    emit('close')
    return
  }
  if (props.items.length === 0) return
  if (ev.key === 'ArrowDown') {
    ev.preventDefault()
    ev.stopPropagation()
    activeIndex.value = (activeIndex.value + 1) % props.items.length
    scrollActiveIntoView()
  } else if (ev.key === 'ArrowUp') {
    ev.preventDefault()
    ev.stopPropagation()
    activeIndex.value = (activeIndex.value - 1 + props.items.length) % props.items.length
    scrollActiveIntoView()
  } else if (ev.key === 'Enter') {
    ev.preventDefault()
    ev.stopPropagation()
    const picked = props.items[activeIndex.value]
    if (picked) emit('select', picked)
  }
}

function onGlobalMouseDown(ev: MouseEvent) {
  if (!props.visible) return
  const target = ev.target as Node | null
  if (popoverRef.value && target && popoverRef.value.contains(target)) return
  emit('close')
}

watch(
  () => [props.visible, props.items, props.anchorX, props.anchorY],
  ([vis]) => {
    if (vis) {
      activeIndex.value = 0
      measuredHeight.value = null
      window.addEventListener('keydown', onKeyDown, true)
      window.addEventListener('mousedown', onGlobalMouseDown, true)
      nextTick(() => {
        if (popoverRef.value) {
          measuredHeight.value = popoverRef.value.offsetHeight
        }
      })
    } else {
      measuredHeight.value = null
      window.removeEventListener('keydown', onKeyDown, true)
      window.removeEventListener('mousedown', onGlobalMouseDown, true)
    }
  },
  { immediate: true }
)

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeyDown, true)
  window.removeEventListener('mousedown', onGlobalMouseDown, true)
})
</script>

<template>
  <div
    v-if="visible"
    ref="popoverRef"
    class="fixed z-[70] rounded-lg border overflow-hidden flex flex-col"
    :style="{
      ...positionStyle,
      maxHeight: `${POPOVER_MAX_H}px`,
      backgroundColor: 'var(--gk-right)',
      borderColor: 'var(--gk-border)',
      color: 'var(--gk-text)',
      boxShadow: '0 14px 36px rgba(0, 0, 0, 0.48)'
    }"
  >
    <!-- Header -->
    <div
      class="px-3 py-2 border-b flex items-center justify-between gap-2 shrink-0 select-none"
      style="background-color: var(--gk-toolbar); border-color: var(--gk-border);"
    >
      <div class="min-w-0 flex items-center gap-2">
        <span class="text-xs font-semibold truncate" style="color: var(--gk-text);">
          {{ title }}
        </span>
        <span
          v-if="subtitle"
          class="text-[11px] truncate"
          style="color: var(--gk-muted);"
        >
          {{ subtitle }}
        </span>
      </div>
      <div class="flex items-center gap-2 shrink-0 text-[11px]" style="color: var(--gk-dim);">
        <span>↑↓ 选择 · Enter 跳转 · Esc</span>
        <button
          type="button"
          class="px-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer text-sm leading-none"
          style="color: var(--gk-muted);"
          title="关闭"
          @click="emit('close')"
        >
          ×
        </button>
      </div>
    </div>

    <!-- Result List -->
    <div ref="listRef" class="overflow-y-auto flex-1 py-1" style="background-color: var(--gk-right);">
      <button
        v-for="(item, idx) in items"
        :key="`${item.relPath}:${item.line}:${item.col}:${idx}`"
        type="button"
        :data-sym-idx="idx"
        class="w-full text-left px-3 py-1.5 flex flex-col gap-0.5 cursor-pointer transition-colors"
        :style="
          idx === activeIndex
            ? 'background-color: var(--gk-select);'
            : 'background-color: transparent;'
        "
        @mouseenter="activeIndex = idx"
        @click="emit('select', item)"
      >
        <div class="flex items-center justify-between gap-2 min-w-0">
          <div class="flex items-center gap-1.5 min-w-0">
            <span
              class="inline-flex items-center justify-center w-4 h-4 rounded text-[9px] font-bold shrink-0"
              :style="{
                background: getFileIconSpec(item.relPath.split('/').pop() || item.relPath).pillBg,
                color: getFileIconSpec(item.relPath.split('/').pop() || item.relPath).pillFg
              }"
            >
              {{ getFileIconSpec(item.relPath.split('/').pop() || item.relPath).badge }}
            </span>
            <span class="font-mono-code text-xs truncate" style="color: var(--gk-text);" :title="item.relPath">
              {{ item.relPath }}
            </span>
            <span class="font-mono-code text-[11px] shrink-0" style="color: var(--gk-dim);">
              :{{ item.line }}
            </span>
            <span
              v-if="item.relPath === currentFile"
              class="px-1.5 py-0 rounded text-[10px] shrink-0"
              style="background: rgba(76,139,245,0.2); color: var(--gk-blue);"
            >
              当前文件
            </span>
          </div>
          <span
            class="px-1.5 py-0 rounded text-[10px] shrink-0"
            style="background: var(--gk-inset); color: var(--gk-muted); border: 1px solid var(--gk-border);"
          >
            {{ kindLabel(item.kind) }}
          </span>
        </div>
        <div class="font-mono-code text-[11.5px] truncate pl-5" style="color: var(--gk-muted);">
          <template v-for="(seg, sIdx) in splitPreview(item.preview, symbol)" :key="sIdx">
            <span
              v-if="seg.hit"
              class="rounded px-0.5 font-semibold"
              style="background: rgba(76, 139, 245, 0.28); color: var(--gk-text);"
            >{{ seg.text }}</span>
            <template v-else>{{ seg.text }}</template>
          </template>
        </div>
      </button>
    </div>
  </div>
</template>
