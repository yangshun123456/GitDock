<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import * as api from '../api/wails'
import type { InkscapeInfo } from '../api/wails'
import { formatByteSize } from '../utils/imageBase64'
import {
  normalizeSvgForIconfont,
  type SvgColorMode,
  type SvgNormalizeResult
} from '../utils/svgIconfont'
import { createZipBytes } from '../utils/zipPack'

interface SvgBatchItem {
  id: string
  name: string
  rawSvg: string
  inkscapeRawSvg?: string
  processing?: boolean
  result: SvgNormalizeResult
}

const fileInputRef = ref<HTMLInputElement | null>(null)
const dragActive = ref(false)

const engineMode = ref<'builtin' | 'inkscape'>('builtin')
const inkscapeInfo = ref<InkscapeInfo>({ available: false, path: '', version: '' })
const batchConverting = ref(false)

const colorMode = ref<SvgColorMode>('keep')
const outlineStroke = ref(true)
const paddingPercent = ref(0)

const items = ref<SvgBatchItem[]>([])
const activeId = ref<string>('')
const codeTab = ref<'output' | 'input'>('output')
const previewBg = ref<'checker' | 'dark' | 'light'>('checker')
const tintColor = ref('#3fb6c6')
const copyTip = ref('')
let copyTimer: ReturnType<typeof setTimeout> | null = null
let seq = 1

const tintSwatches = [
  { label: '青色', color: '#3fb6c6' },
  { label: '纯白', color: '#ffffff' },
  { label: '品牌蓝', color: '#4c8bf5' },
  { label: '警示红', color: '#e5534b' },
  { label: '深灰', color: '#1f2937' }
]

const sampleSvg = `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="#333333" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <rect x="0" y="0" width="24" height="24" fill="none" stroke="none" />
  <path d="M12 13v8" />
  <path d="m9 18 3 3 3-3" />
  <path d="M4 14.9A7 7 0 1 1 15.71 8h1.79a4.5 4.5 0 0 1 2.5 8.24" />
</svg>`

const activeItem = computed(() => items.value.find((it) => it.id === activeId.value) || null)
const validItems = computed(() => items.value.filter((it) => it.result.ok))

function runNormalize(rawSvg: string, sourceOverride?: string): SvgNormalizeResult {
  const input = sourceOverride || rawSvg
  return normalizeSvgForIconfont(input, {
    targetSize: 1024,
    paddingPercent: paddingPercent.value,
    colorMode: colorMode.value,
    outlineStroke: engineMode.value === 'inkscape' ? false : outlineStroke.value,
    precision: 2
  })
}

async function processSingleWithActiveEngine(item: SvgBatchItem) {
  if (engineMode.value === 'inkscape' && inkscapeInfo.value.available && item.rawSvg.trim()) {
    item.processing = true
    try {
      const converted = await api.convertSvgWithInkscape(item.rawSvg)
      item.inkscapeRawSvg = converted
      const res = runNormalize(item.rawSvg, converted)
      res.issues.unshift({
        code: 'inkscape-engine',
        severity: 'fixed',
        message: `已使用本机 ${inkscapeInfo.value.version || 'Inkscape'} 完成对象/描边/文字转路径`
      })
      item.result = res
    } catch (err) {
      item.result = {
        ...runNormalize(item.rawSvg),
        ok: false,
        error: err instanceof Error ? err.message : String(err)
      }
    } finally {
      item.processing = false
    }
    return
  }
  item.result = runNormalize(item.rawSvg)
}

async function reprocessAll() {
  if (engineMode.value === 'inkscape' && inkscapeInfo.value.available) {
    batchConverting.value = true
    try {
      for (const it of items.value) {
        if (it.inkscapeRawSvg) {
          const res = runNormalize(it.rawSvg, it.inkscapeRawSvg)
          res.issues.unshift({
            code: 'inkscape-engine',
            severity: 'fixed',
            message: `已使用本机 ${inkscapeInfo.value.version || 'Inkscape'} 完成对象/描边/文字转路径`
          })
          it.result = res
        } else {
          await processSingleWithActiveEngine(it)
        }
      }
    } finally {
      batchConverting.value = false
    }
    return
  }
  items.value = items.value.map((it) => ({
    ...it,
    result: runNormalize(it.rawSvg)
  }))
}

watch([colorMode, outlineStroke, paddingPercent, engineMode], () => {
  if (items.value.length > 0) {
    void reprocessAll()
  }
})

onMounted(async () => {
  try {
    const info = await api.detectInkscape()
    inkscapeInfo.value = info
  } catch {
    // Ignore outside desktop runtime
  }
})

function ensureSvgFileName(name: string): string {
  const clean = name.trim() || `icon-${seq}`
  return clean.toLowerCase().endsWith('.svg') ? clean : `${clean}.svg`
}

function addSvgItem(name: string, rawSvg: string, select = true) {
  const id = `svg-${Date.now()}-${seq++}`
  const item: SvgBatchItem = {
    id,
    name: ensureSvgFileName(name),
    rawSvg,
    result: runNormalize(rawSvg)
  }
  items.value.push(item)
  if (select || !activeId.value) {
    activeId.value = id
  }
  if (engineMode.value === 'inkscape' && inkscapeInfo.value.available && rawSvg.trim()) {
    void processSingleWithActiveEngine(items.value[items.value.length - 1])
  }
}

async function handleFiles(fileList: FileList | File[]) {
  const arr = Array.from(fileList)
  let firstAddedId = ''
  const addedItems: SvgBatchItem[] = []
  for (const file of arr) {
    if (!file.name.toLowerCase().endsWith('.svg') && file.type !== 'image/svg+xml') {
      continue
    }
    const text = await file.text()
    const id = `svg-${Date.now()}-${seq++}`
    const item: SvgBatchItem = {
      id,
      name: ensureSvgFileName(file.name),
      rawSvg: text,
      result: runNormalize(text)
    }
    items.value.push(item)
    addedItems.push(items.value[items.value.length - 1])
    if (!firstAddedId) firstAddedId = id
  }
  if (firstAddedId) {
    activeId.value = firstAddedId
    codeTab.value = 'output'
  }
  if (engineMode.value === 'inkscape' && inkscapeInfo.value.available && addedItems.length > 0) {
    batchConverting.value = true
    try {
      for (const it of addedItems) {
        await processSingleWithActiveEngine(it)
      }
    } finally {
      batchConverting.value = false
    }
  }
}

function triggerFilePicker() {
  fileInputRef.value?.click()
}

function onFileInputChange(ev: Event) {
  const input = ev.target as HTMLInputElement
  if (input.files && input.files.length > 0) {
    void handleFiles(input.files)
  }
  input.value = ''
}

function onDrop(ev: DragEvent) {
  dragActive.value = false
  if (ev.dataTransfer?.files && ev.dataTransfer.files.length > 0) {
    void handleFiles(ev.dataTransfer.files)
  }
}

function createEmptyPasteItem() {
  addSvgItem(`pasted-icon-${seq}.svg`, '', true)
  codeTab.value = 'input'
}

function loadSampleIcon() {
  addSvgItem('cloud-download.svg', sampleSvg, true)
  codeTab.value = 'output'
}

function onActiveRawInput(ev: Event) {
  const it = activeItem.value
  if (!it) return
  const nextRaw = (ev.target as HTMLTextAreaElement).value
  it.rawSvg = nextRaw
  it.inkscapeRawSvg = undefined
  if (engineMode.value === 'inkscape' && inkscapeInfo.value.available) {
    void processSingleWithActiveEngine(it)
  } else {
    it.result = runNormalize(nextRaw)
  }
}

function removeItem(id: string) {
  const idx = items.value.findIndex((it) => it.id === id)
  if (idx < 0) return
  items.value.splice(idx, 1)
  if (activeId.value === id) {
    activeId.value = items.value[Math.max(0, idx - 1)]?.id || ''
  }
}

function clearAll() {
  items.value = []
  activeId.value = ''
}

function svgToDataUrl(svg: string, tint?: string): string {
  if (!svg || !svg.trim()) return ''
  let prepared = svg.trim()
  if (tint && colorMode.value !== 'keep') {
    // Inject monochrome fill/color on root <svg> to simulate iconfont CSS color styling
    prepared = prepared.replace(
      /<svg\b([^>]*)>/i,
      `<svg$1 fill="${tint}" style="color:${tint};">`
    )
  }
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(prepared)}`
}

async function copyText(text: string, label: string) {
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    copyTip.value = `✓ 已复制${label}`
    if (copyTimer) clearTimeout(copyTimer)
    copyTimer = setTimeout(() => {
      copyTip.value = ''
    }, 2000)
  } catch {
    copyTip.value = '复制失败，请手动选中复制'
  }
}

function copySingleSvg(item: SvgBatchItem) {
  if (!item.result.ok) return
  void copyText(item.result.outputSvg, ` ${item.name}`)
}

function copyAllSvgs() {
  const okList = validItems.value
  if (okList.length === 0) return
  if (okList.length === 1) {
    void copyText(okList[0].result.outputSvg, ` ${okList[0].name}`)
    return
  }
  const combined = okList
    .map((it) => `<!-- ${it.name} -->\n${it.result.outputSvg}`)
    .join('\n\n')
  void copyText(combined, `全部 ${okList.length} 个规范 SVG`)
}

function showStatusTip(msg: string) {
  copyTip.value = msg
  if (copyTimer) clearTimeout(copyTimer)
  copyTimer = setTimeout(() => {
    copyTip.value = ''
  }, 2600)
}

function uint8ToBase64(bytes: Uint8Array): string {
  let binary = ''
  const chunkSize = 0x8000
  for (let i = 0; i < bytes.length; i += chunkSize) {
    binary += String.fromCharCode(...bytes.subarray(i, i + chunkSize))
  }
  return btoa(binary)
}

async function downloadSingleSvg(item: SvgBatchItem) {
  if (!item.result.ok) return
  try {
    const saved = await api.saveTextFileDialog(item.name, item.result.outputSvg)
    if (saved) {
      showStatusTip(`✓ 已保存 ${item.name}`)
    }
  } catch (err) {
    showStatusTip(`保存失败：${err instanceof Error ? err.message : String(err)}`)
  }
}

function deduplicateZipName(rawName: string, used: Set<string>): string {
  let candidate = rawName
  let n = 2
  while (used.has(candidate.toLowerCase())) {
    const dot = rawName.lastIndexOf('.')
    candidate = dot > 0 ? `${rawName.slice(0, dot)}-${n}${rawName.slice(dot)}` : `${rawName}-${n}`
    n++
  }
  used.add(candidate.toLowerCase())
  return candidate
}

async function exportBatchZip() {
  const okList = validItems.value
  if (okList.length === 0) return
  if (okList.length === 1) {
    await downloadSingleSvg(okList[0])
    return
  }
  const usedNames = new Set<string>()
  const entries = okList.map((it) => ({
    name: deduplicateZipName(it.name, usedNames),
    content: it.result.outputSvg
  }))
  try {
    const zipBytes = createZipBytes(entries)
    const b64 = uint8ToBase64(zipBytes)
    const zipName = `iconfont-svgs-${okList.length}.zip`
    const saved = await api.saveBase64FileDialog(zipName, b64)
    if (saved) {
      showStatusTip(`✓ 已导出 ${zipName}`)
    }
  } catch (err) {
    showStatusTip(`导出失败：${err instanceof Error ? err.message : String(err)}`)
  }
}
</script>

<template>
  <section
    class="flex-1 flex flex-col min-w-0 min-h-0 overflow-hidden relative"
    @dragenter.prevent="dragActive = true"
    @dragover.prevent="dragActive = true"
    @dragleave.prevent="dragActive = false"
    @drop.prevent="onDrop"
  >
    <input
      ref="fileInputRef"
      type="file"
      accept=".svg,image/svg+xml"
      multiple
      class="hidden"
      @change="onFileInputChange"
    />

    <!-- Top Controls & Batch Export Bar -->
    <div
      class="px-4 py-2.5 border-b flex flex-wrap items-center justify-between gap-2 shrink-0 select-none"
      style="background: var(--gk-canvas); border-color: var(--gk-divider);"
    >
      <div class="flex flex-wrap items-center gap-2">
        <button
          type="button"
          class="px-3 py-1 rounded text-xs font-semibold cursor-pointer"
          style="background: var(--gk-blue); color: #fff;"
          @click="triggerFilePicker"
        >
          + 导入 SVG（可多选）
        </button>

        <button
          type="button"
          class="px-2.5 py-1 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer"
          style="border: 1px solid var(--gk-border); color: var(--gk-text);"
          @click="createEmptyPasteItem"
        >
          粘贴 SVG
        </button>

        <button
          type="button"
          class="px-2.5 py-1 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer"
          style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
          @click="loadSampleIcon"
        >
          加载示例
        </button>

        <!-- Normalization Options -->
        <div
          class="flex flex-wrap items-center gap-2.5 pl-2.5 border-l text-xs"
          style="border-color: var(--gk-divider);"
        >
          <label class="flex items-center gap-1.5" style="color: var(--gk-muted);">
            <span>引擎</span>
            <select
              v-model="engineMode"
              class="px-2 py-0.5 rounded border text-xs cursor-pointer focus:outline-none"
              style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text);"
              :title="inkscapeInfo.available ? `检测到本机 ${inkscapeInfo.version}` : '未检测到本机 Inkscape，默认使用内置引擎'"
            >
              <option value="builtin">内置快速引擎</option>
              <option v-if="inkscapeInfo.available" value="inkscape">
                Inkscape 原生引擎 ({{ inkscapeInfo.version || '已安装' }})
              </option>
            </select>
          </label>

          <label class="flex items-center gap-1.5" style="color: var(--gk-muted);">
            <span>颜色</span>
            <select
              v-model="colorMode"
              class="px-2 py-0.5 rounded border text-xs cursor-pointer focus:outline-none"
              style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text);"
            >
              <option value="keep">保留原色（与 Inkscape 一致，推荐）</option>
              <option value="strip">单色去色（仅限纯单色图标）</option>
              <option value="currentColor">统一 currentColor</option>
            </select>
          </label>

          <label v-if="engineMode === 'builtin'" class="flex items-center gap-1.5 cursor-pointer" style="color: var(--gk-text);">
            <input v-model="outlineStroke" type="checkbox" class="accent-[var(--gk-teal)] cursor-pointer" />
            <span>描边转轮廓</span>
          </label>
          <span
            v-else-if="batchConverting"
            class="px-2 py-0.5 rounded text-[11px]"
            style="background: rgba(63,182,198,0.16); color: var(--gk-teal);"
          >
            Inkscape 转曲处理中...
          </span>

          <label class="flex items-center gap-1.5" style="color: var(--gk-muted);">
            <span>留白</span>
            <input
              v-model.number="paddingPercent"
              type="range"
              min="0"
              max="16"
              step="2"
              class="w-16 accent-[var(--gk-teal)] cursor-pointer"
            />
            <span class="font-mono-code w-7" style="color: var(--gk-teal);">{{ paddingPercent }}%</span>
          </label>
        </div>
      </div>

      <div class="flex flex-wrap items-center gap-1.5 text-xs">
        <span v-if="copyTip" class="font-medium mr-1" style="color: var(--gk-green);">{{ copyTip }}</span>
        <button
          type="button"
          class="px-2.5 py-1 rounded font-medium cursor-pointer disabled:opacity-40"
          style="border: 1px solid rgba(63,182,198,0.5); background: rgba(63,182,198,0.14); color: var(--gk-teal);"
          :disabled="validItems.length === 0"
          title="将全部已规范化的 SVG 代码一键复制到剪贴板"
          @click="copyAllSvgs"
        >
          一键复制全部 ({{ validItems.length }})
        </button>
        <button
          type="button"
          class="px-2.5 py-1 rounded font-semibold cursor-pointer disabled:opacity-40"
          style="background: var(--gk-green-btn-active); color: #fff;"
          :disabled="validItems.length === 0"
          :title="validItems.length > 1 ? '打包为 ZIP 下载全部规范化后的 SVG 文件' : '下载规范化后的 SVG 文件'"
          @click="exportBatchZip"
        >
          {{ validItems.length > 1 ? `导出 ZIP (${validItems.length})` : '导出 SVG' }}
        </button>
        <button
          type="button"
          class="px-2 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
          style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
          :disabled="items.length === 0"
          @click="clearAll"
        >
          清空
        </button>
      </div>
    </div>

    <!-- Full-Area Drag Overlay -->
    <div
      v-if="dragActive"
      class="absolute inset-3 z-30 rounded-xl border-2 border-dashed flex flex-col items-center justify-center gap-2 pointer-events-none"
      style="background: rgba(15, 23, 42, 0.78); border-color: var(--gk-teal); color: var(--gk-teal);"
    >
      <div class="text-base font-semibold">松开鼠标，批量导入并按 iconfont 规范处理 SVG</div>
      <div class="text-xs" style="color: var(--gk-muted);">支持一次拖入多个 .svg 图标文件</div>
    </div>

    <!-- Empty Dropzone State -->
    <div
      v-if="items.length === 0"
      class="flex-1 flex flex-col items-center justify-center p-8 text-center cursor-pointer"
      style="background: var(--gk-canvas);"
      @click="triggerFilePicker"
    >
      <div
        class="w-16 h-16 rounded-2xl flex items-center justify-center mb-4"
        style="background: rgba(251, 146, 60, 0.16); color: #fb923c;"
      >
        <svg class="w-8 h-8" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
          <path d="M12 3l8 4.5v9L12 21l-8-4.5v-9L12 3z" />
          <path d="m12 12 8-4.5" />
          <path d="M12 12v9" />
          <path d="M12 12 4 7.5" />
        </svg>
      </div>
      <div class="text-base font-semibold" style="color: var(--gk-text);">
        批量拖入多个 .svg 文件，一键转为 iconfont 合规图标
      </div>
      <div class="text-xs mt-2 max-w-xl leading-relaxed" style="color: var(--gk-muted);">
        自动归一化到 <span class="font-mono-code" style="color: var(--gk-teal);">1024×1024</span> 画布 ·
        描边 <span class="font-mono-code">stroke</span> 自动转填充轮廓 ·
        剔除透明占位底框防黑块 ·
        基本图形/嵌套分组/transform 统一烘焙为标准 <span class="font-mono-code">&lt;path&gt;</span> ·
        支持批量导出 ZIP 或一键复制全部 SVG。
      </div>
      <div class="flex items-center gap-2.5 mt-5" @click.stop>
        <button
          type="button"
          class="px-4 py-1.5 rounded-lg text-xs font-semibold cursor-pointer"
          style="background: var(--gk-blue); color: #fff;"
          @click="triggerFilePicker"
        >
          选择多个 SVG 文件
        </button>
        <button
          type="button"
          class="px-3.5 py-1.5 rounded-lg text-xs hover:bg-[var(--gk-hover)] cursor-pointer"
          style="border: 1px solid var(--gk-border); color: var(--gk-text);"
          @click="createEmptyPasteItem"
        >
          手动粘贴 SVG 代码
        </button>
        <button
          type="button"
          class="px-3.5 py-1.5 rounded-lg text-xs hover:bg-[var(--gk-hover)] cursor-pointer"
          style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
          @click="loadSampleIcon"
        >
          试用示例图标
        </button>
      </div>
    </div>

    <!-- Batch Workspace: Left Queue | Right Visual Compare + Audit + Code -->
    <div v-else class="flex-1 flex min-h-0 overflow-hidden">
      <!-- Left Batch Queue -->
      <aside
        class="w-64 shrink-0 border-r flex flex-col min-h-0 overflow-hidden"
        style="background: var(--gk-left); border-color: var(--gk-border);"
      >
        <div
          class="px-3 py-2 border-b flex items-center justify-between text-xs shrink-0 select-none"
          style="border-color: var(--gk-divider); color: var(--gk-muted);"
        >
          <span>待处理队列 ({{ items.length }})</span>
          <span class="font-mono-code" style="color: var(--gk-green);">{{ validItems.length }}/{{ items.length }} 合规</span>
        </div>

        <div class="flex-1 overflow-y-auto p-1.5 space-y-1">
          <div
            v-for="it in items"
            :key="it.id"
            class="group p-2 rounded-lg border cursor-pointer flex items-center gap-2.5 transition-colors"
            :style="
              it.id === activeId
                ? 'background: var(--gk-select); border-color: var(--gk-blue);'
                : 'background: transparent; border-color: transparent;'
            "
            @click="activeId = it.id"
          >
            <div
              class="w-9 h-9 rounded-md border shrink-0 flex items-center justify-center p-1 svg-checker"
              style="border-color: var(--gk-divider);"
            >
              <img
                v-if="it.result.ok"
                :src="svgToDataUrl(it.result.outputSvg, tintColor)"
                :alt="it.name"
                class="w-full h-full object-contain"
              />
              <span v-else class="text-xs font-bold" style="color: var(--gk-red);">!</span>
            </div>

            <div class="min-w-0 flex-1">
              <div class="text-xs font-medium truncate" style="color: var(--gk-text);" :title="it.name">
                {{ it.name }}
              </div>
              <div class="flex items-center gap-1.5 mt-0.5 text-[11px]">
                <span
                  v-if="it.result.ok && !it.result.issues.some((x) => x.severity === 'warn')"
                  style="color: var(--gk-green);"
                >
                  ✓ 已规范 · {{ it.result.pathCount }} 路径
                </span>
                <span v-else-if="it.result.ok" style="color: var(--gk-amber);">
                  ⚠ 已处理 · 有提示
                </span>
                <span v-else style="color: var(--gk-red);">✕ 待输入/失败</span>
              </div>
            </div>

            <div class="flex items-center gap-0.5 opacity-0 group-hover:opacity-100 shrink-0">
              <button
                v-if="it.result.ok"
                type="button"
                class="px-1 py-0.5 rounded text-[11px] hover:bg-[var(--gk-hover)] cursor-pointer"
                style="color: var(--gk-teal);"
                title="复制此规范 SVG"
                @click.stop="copySingleSvg(it)"
              >
                复制
              </button>
              <button
                type="button"
                class="px-1 py-0.5 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer"
                style="color: var(--gk-muted);"
                title="移除"
                @click.stop="removeItem(it.id)"
              >
                ×
              </button>
            </div>
          </div>
        </div>
      </aside>

      <!-- Right Detail Inspector -->
      <div v-if="activeItem" class="flex-1 flex flex-col min-w-0 min-h-0 overflow-hidden" style="background: var(--gk-canvas);">
        <!-- Preview + Compare Row -->
        <div class="p-4 border-b space-y-3 shrink-0" style="border-color: var(--gk-divider);">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex items-center gap-2 min-w-0">
              <input
                v-model="activeItem.name"
                type="text"
                class="px-2 py-0.5 rounded border font-mono-code text-xs focus:outline-none w-52"
                style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text);"
                title="导出文件名"
              />
              <span v-if="activeItem.result.ok" class="font-mono-code text-xs" style="color: var(--gk-muted);">
                {{ activeItem.result.originalViewBox }} → {{ activeItem.result.normalizedViewBox }}
                · {{ formatByteSize(activeItem.result.originalBytes) }} → {{ formatByteSize(activeItem.result.outputBytes) }}
              </span>
            </div>

            <!-- Monochrome Simulation Tint Swatches & Bg Toggle -->
            <div class="flex flex-wrap items-center gap-2 text-xs select-none">
              <div v-if="colorMode !== 'keep'" class="flex items-center gap-1">
                <span style="color: var(--gk-dim);">着色模拟</span>
                <button
                  v-for="sw in tintSwatches"
                  :key="sw.color"
                  type="button"
                  class="w-4 h-4 rounded-full cursor-pointer border"
                  :style="{
                    background: sw.color,
                    borderColor: tintColor === sw.color ? 'var(--gk-teal)' : 'var(--gk-border)',
                    boxShadow: tintColor === sw.color ? '0 0 0 2px rgba(63,182,198,0.35)' : 'none'
                  }"
                  :title="`模拟 iconfont CSS color: ${sw.color}`"
                  @click="tintColor = sw.color"
                />
              </div>

              <div class="flex items-center gap-1 pl-2 border-l" style="border-color: var(--gk-divider);">
                <button
                  type="button"
                  class="px-1.5 py-0.5 rounded text-[11px] cursor-pointer"
                  :style="previewBg === 'checker' ? 'background: var(--gk-select); color: var(--gk-text);' : 'color: var(--gk-muted);'"
                  @click="previewBg = 'checker'"
                >
                  网格
                </button>
                <button
                  type="button"
                  class="px-1.5 py-0.5 rounded text-[11px] cursor-pointer"
                  :style="previewBg === 'dark' ? 'background: var(--gk-select); color: var(--gk-text);' : 'color: var(--gk-muted);'"
                  @click="previewBg = 'dark'"
                >
                  深底
                </button>
                <button
                  type="button"
                  class="px-1.5 py-0.5 rounded text-[11px] cursor-pointer"
                  :style="previewBg === 'light' ? 'background: var(--gk-select); color: var(--gk-text);' : 'color: var(--gk-muted);'"
                  @click="previewBg = 'light'"
                >
                  浅底
                </button>
              </div>
            </div>
          </div>

          <!-- Before / After Side-by-Side Preview Cards -->
          <div class="grid grid-cols-2 gap-3">
            <div class="rounded-lg border overflow-hidden" style="border-color: var(--gk-border);">
              <div
                class="px-3 py-1 text-[11px] border-b flex items-center justify-between"
                style="background: var(--gk-left); border-color: var(--gk-divider); color: var(--gk-muted);"
              >
                <span>原始 SVG</span>
                <span class="font-mono-code">{{ activeItem.result.originalViewBox || '-' }}</span>
              </div>
              <div
                class="h-36 flex items-center justify-center p-4"
                :class="previewBg === 'checker' ? 'svg-checker' : ''"
                :style="previewBg === 'dark' ? 'background: #12151c;' : previewBg === 'light' ? 'background: #f5f7fa;' : undefined"
              >
                <img
                  v-if="activeItem.rawSvg.trim()"
                  :src="svgToDataUrl(activeItem.rawSvg)"
                  alt="original"
                  class="max-w-full max-h-full object-contain"
                />
                <span v-else class="text-xs" style="color: var(--gk-dim);">请在下方粘贴原始 SVG 代码</span>
              </div>
            </div>

            <div class="rounded-lg border overflow-hidden" style="border-color: var(--gk-border);">
              <div
                class="px-3 py-1 text-[11px] border-b flex items-center justify-between"
                style="background: var(--gk-left); border-color: var(--gk-divider); color: var(--gk-teal);"
              >
                <span>规范化后（iconfont 1024×1024）</span>
                <span v-if="activeItem.result.ok" class="font-mono-code">{{ activeItem.result.pathCount }} 个 &lt;path&gt;</span>
              </div>
              <div
                class="h-36 flex items-center justify-center p-4"
                :class="previewBg === 'checker' ? 'svg-checker' : ''"
                :style="previewBg === 'dark' ? 'background: #12151c;' : previewBg === 'light' ? 'background: #f5f7fa;' : undefined"
              >
                <img
                  v-if="activeItem.result.ok"
                  :src="svgToDataUrl(activeItem.result.outputSvg, tintColor)"
                  alt="normalized"
                  class="max-w-full max-h-full object-contain"
                />
                <span v-else class="text-xs" style="color: var(--gk-red);">
                  {{ activeItem.result.error || '无法规范化' }}
                </span>
              </div>
            </div>
          </div>

          <!-- Compliance Audit Chips -->
          <div v-if="activeItem.result.issues.length > 0" class="flex flex-wrap gap-1.5">
            <span
              v-for="iss in activeItem.result.issues"
              :key="iss.code"
              class="px-2 py-0.5 rounded text-[11px] border"
              :style="
                iss.severity === 'warn'
                  ? 'background: rgba(226,164,59,0.14); border-color: rgba(226,164,59,0.45); color: #f6d38b;'
                  : 'background: rgba(56,161,105,0.12); border-color: rgba(56,161,105,0.4); color: var(--gk-green);'
              "
            >
              {{ iss.severity === 'warn' ? '⚠' : '✓' }} {{ iss.message }}
            </span>
          </div>
        </div>

        <!-- Source / Normalized SVG Code Area -->
        <div class="flex-1 flex flex-col min-h-0 overflow-hidden">
          <div
            class="px-4 py-2 border-b flex items-center justify-between gap-2 text-xs shrink-0 select-none"
            style="background: var(--gk-left); border-color: var(--gk-divider);"
          >
            <div
              class="flex items-center p-0.5 rounded border text-[11px]"
              style="background: var(--gk-inset); border-color: var(--gk-border);"
            >
              <button
                type="button"
                class="px-2.5 py-0.5 rounded cursor-pointer transition-colors"
                :style="codeTab === 'output' ? 'background: var(--gk-toolbar); color: var(--gk-text); font-weight: 600;' : 'color: var(--gk-muted);'"
                @click="codeTab = 'output'"
              >
                规范化后代码
              </button>
              <button
                type="button"
                class="px-2.5 py-0.5 rounded cursor-pointer transition-colors"
                :style="codeTab === 'input' ? 'background: var(--gk-toolbar); color: var(--gk-text); font-weight: 600;' : 'color: var(--gk-muted);'"
                @click="codeTab = 'input'"
              >
                原始 SVG 输入（可编辑）
              </button>
            </div>

            <div class="flex items-center gap-1.5">
              <button
                type="button"
                class="px-2.5 py-0.5 rounded text-[11px] hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
                style="border: 1px solid var(--gk-border); color: var(--gk-text);"
                :disabled="!activeItem.result.ok"
                @click="copySingleSvg(activeItem)"
              >
                复制当前 SVG
              </button>
              <button
                type="button"
                class="px-2.5 py-0.5 rounded text-[11px] hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
                style="border: 1px solid var(--gk-border); color: var(--gk-teal);"
                :disabled="!activeItem.result.ok"
                @click="downloadSingleSvg(activeItem)"
              >
                下载当前 .svg
              </button>
            </div>
          </div>

          <textarea
            v-if="codeTab === 'output'"
            :value="activeItem.result.outputSvg"
            readonly
            spellcheck="false"
            class="flex-1 w-full p-3.5 font-mono-code text-xs leading-relaxed resize-none focus:outline-none"
            style="background: var(--gk-canvas); color: var(--gk-text);"
          />
          <textarea
            v-else
            :value="activeItem.rawSvg"
            spellcheck="false"
            placeholder="在此粘贴任意 SVG 源码（支持 Figma / Sketch / Illustrator / Lucide 导出代码），右侧与上方将实时按 iconfont 规范转换..."
            class="flex-1 w-full p-3.5 font-mono-code text-xs leading-relaxed resize-none focus:outline-none"
            style="background: var(--gk-canvas); color: var(--gk-text);"
            @input="onActiveRawInput"
          />
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.svg-checker {
  background-color: var(--gk-canvas);
  background-image:
    linear-gradient(45deg, rgba(148, 163, 184, 0.16) 25%, transparent 25%),
    linear-gradient(-45deg, rgba(148, 163, 184, 0.16) 25%, transparent 25%),
    linear-gradient(45deg, transparent 75%, rgba(148, 163, 184, 0.16) 75%),
    linear-gradient(-45deg, transparent 75%, rgba(148, 163, 184, 0.16) 75%);
  background-size: 16px 16px;
  background-position: 0 0, 0 8px, 8px -8px, -8px 0;
}
</style>
