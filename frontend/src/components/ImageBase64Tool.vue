<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import * as api from '../api/wails'
import {
  buildCssBackground,
  buildImgTag,
  formatByteSize,
  mimeToExtension,
  parseImageBase64Input,
  stripDataUrlPrefix
} from '../utils/imageBase64'

const props = defineProps<{
  active: boolean
}>()

type OutputFormat = 'original' | 'image/png' | 'image/jpeg' | 'image/webp'
type PreviewBg = 'checker' | 'dark' | 'light'

const fileInputRef = ref<HTMLInputElement | null>(null)
const dragActive = ref(false)
const previewBg = ref<PreviewBg>('checker')

// Original uploaded file state (enables lossless re-encoding when user changes format/quality)
const sourceFileName = ref('')
const sourceMime = ref('')
const sourceOriginalBytes = ref(0)
const sourceOriginalDataUrl = ref('')

// Active output state (synced with textarea for bidirectional image <-> Base64 conversion)
const currentDataUrl = ref('')
const currentMime = ref('')
const currentBytes = ref(0)
const imgWidth = ref(0)
const imgHeight = ref(0)

const outputFormat = ref<OutputFormat>('original')
const quality = ref(88)
const displayMode = ref<'dataUrl' | 'raw'>('dataUrl')
const textValue = ref('')
const parseError = ref('')
const copyTip = ref('')
let copyTimer: ReturnType<typeof setTimeout> | null = null

const isLossyFormat = computed(() => outputFormat.value === 'image/jpeg' || outputFormat.value === 'image/webp')
const canReencode = computed(() => Boolean(sourceOriginalDataUrl.value))
const base64CharCount = computed(() => stripDataUrlPrefix(currentDataUrl.value).length)

const sizeChangeHint = computed(() => {
  if (!sourceOriginalBytes.value || !currentBytes.value) return ''
  if (outputFormat.value === 'original') return ''
  const diff = currentBytes.value - sourceOriginalBytes.value
  const pct = Math.round((diff / sourceOriginalBytes.value) * 100)
  if (pct < 0) return `体积减少 ${Math.abs(pct)}%`
  if (pct > 0) return `体积增加 ${pct}%`
  return '体积基本一致'
})

function syncTextareaFromDataUrl(dataUrl: string) {
  if (!dataUrl) {
    textValue.value = ''
    return
  }
  textValue.value = displayMode.value === 'raw' ? stripDataUrlPrefix(dataUrl) : dataUrl
}

function loadImageDimensions(dataUrl: string): Promise<{ width: number; height: number }> {
  return new Promise((resolve) => {
    const img = new Image()
    img.onload = () => resolve({ width: img.naturalWidth || img.width, height: img.naturalHeight || img.height })
    img.onerror = () => resolve({ width: 0, height: 0 })
    img.src = dataUrl
  })
}

async function applyOutputDataUrl(dataUrl: string, mime: string, estimatedBytes?: number) {
  currentDataUrl.value = dataUrl
  currentMime.value = mime
  currentBytes.value = estimatedBytes ?? parseImageBase64Input(dataUrl).estimatedBytes
  parseError.value = ''
  syncTextareaFromDataUrl(dataUrl)
  const dims = await loadImageDimensions(dataUrl)
  imgWidth.value = dims.width
  imgHeight.value = dims.height
}

async function reencodeFromSource() {
  if (!sourceOriginalDataUrl.value) return
  if (outputFormat.value === 'original') {
    await applyOutputDataUrl(sourceOriginalDataUrl.value, sourceMime.value, sourceOriginalBytes.value)
    return
  }

  const targetMime = outputFormat.value
  const img = new Image()
  img.onload = async () => {
    const w = img.naturalWidth || img.width
    const h = img.naturalHeight || img.height
    if (!w || !h) {
      parseError.value = '无法读取图片尺寸进行格式转换'
      return
    }
    const canvas = document.createElement('canvas')
    canvas.width = w
    canvas.height = h
    const ctx = canvas.getContext('2d')
    if (!ctx) return
    if (targetMime === 'image/jpeg') {
      ctx.fillStyle = '#ffffff'
      ctx.fillRect(0, 0, w, h)
    }
    ctx.drawImage(img, 0, 0, w, h)
    const encoded = isLossyFormat.value
      ? canvas.toDataURL(targetMime, quality.value / 100)
      : canvas.toDataURL(targetMime)
    await applyOutputDataUrl(encoded, targetMime)
  }
  img.onerror = () => {
    parseError.value = '图片解码失败，无法转换格式'
  }
  img.src = sourceOriginalDataUrl.value
}

function handleFileObject(file: File) {
  if (!file.type.startsWith('image/') && !/\.(png|jpe?g|webp|gif|svg|ico|bmp|avif)$/i.test(file.name)) {
    parseError.value = `文件「${file.name}」不是受支持的图片格式`
    return
  }
  const reader = new FileReader()
  reader.onload = async () => {
    const dataUrl = typeof reader.result === 'string' ? reader.result : ''
    if (!dataUrl) {
      parseError.value = '读取图片文件失败'
      return
    }
    const parsed = parseImageBase64Input(dataUrl)
    sourceFileName.value = file.name
    sourceMime.value = file.type || parsed.mime || 'image/png'
    sourceOriginalBytes.value = file.size
    sourceOriginalDataUrl.value = dataUrl
    outputFormat.value = 'original'
    await applyOutputDataUrl(dataUrl, sourceMime.value, file.size)
  }
  reader.onerror = () => {
    parseError.value = '读取本地图片失败'
  }
  reader.readAsDataURL(file)
}

function triggerFilePicker() {
  fileInputRef.value?.click()
}

function onFileInputChange(ev: Event) {
  const input = ev.target as HTMLInputElement
  const file = input.files?.[0]
  if (file) {
    handleFileObject(file)
  }
  input.value = ''
}

function onDrop(ev: DragEvent) {
  dragActive.value = false
  const file = ev.dataTransfer?.files?.[0]
  if (file) {
    handleFileObject(file)
  }
}

function onWindowPaste(ev: ClipboardEvent) {
  if (!props.active) return
  const items = ev.clipboardData?.items
  if (!items) return
  for (let i = 0; i < items.length; i++) {
    const item = items[i]
    if (item.type.startsWith('image/')) {
      const file = item.getAsFile()
      if (file) {
        ev.preventDefault()
        const ext = mimeToExtension(file.type)
        const named = new File([file], file.name || `clipboard-${Date.now()}.${ext}`, { type: file.type })
        handleFileObject(named)
        return
      }
    }
  }
}

async function onTextareaInput(ev: Event) {
  const val = (ev.target as HTMLTextAreaElement).value
  textValue.value = val
  if (!val.trim()) {
    clearAll()
    return
  }
  const parsed = parseImageBase64Input(val)
  if (!parsed.ok) {
    parseError.value = parsed.error || '无法解析为有效图片'
    return
  }
  // User manually pasted Base64 -> reset source upload state and show decoded preview
  sourceFileName.value = `decoded.${parsed.ext}`
  sourceMime.value = parsed.mime
  sourceOriginalBytes.value = parsed.estimatedBytes
  sourceOriginalDataUrl.value = parsed.dataUrl
  outputFormat.value = 'original'
  currentDataUrl.value = parsed.dataUrl
  currentMime.value = parsed.mime
  currentBytes.value = parsed.estimatedBytes
  parseError.value = ''
  const dims = await loadImageDimensions(parsed.dataUrl)
  imgWidth.value = dims.width
  imgHeight.value = dims.height
}

function clearAll() {
  sourceFileName.value = ''
  sourceMime.value = ''
  sourceOriginalBytes.value = 0
  sourceOriginalDataUrl.value = ''
  currentDataUrl.value = ''
  currentMime.value = ''
  currentBytes.value = 0
  imgWidth.value = 0
  imgHeight.value = 0
  outputFormat.value = 'original'
  textValue.value = ''
  parseError.value = ''
}

async function copySnippet(text: string, label: string) {
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    copyTip.value = `✓ 已复制${label}`
    if (copyTimer) clearTimeout(copyTimer)
    copyTimer = setTimeout(() => {
      copyTip.value = ''
    }, 1800)
  } catch {
    parseError.value = '复制失败，请手动选中文本框内容复制'
  }
}

function copyDataUrl() {
  void copySnippet(currentDataUrl.value, ' Data URL')
}

function copyRawBase64() {
  void copySnippet(stripDataUrlPrefix(currentDataUrl.value), '纯 Base64')
}

function copyImgTag() {
  const alt = sourceFileName.value.replace(/\.[^.]+$/, '') || 'image'
  void copySnippet(buildImgTag(currentDataUrl.value, alt), ' <img> 标签')
}

function copyCssBg() {
  void copySnippet(buildCssBackground(currentDataUrl.value), ' CSS background')
}

async function downloadImage() {
  if (!currentDataUrl.value) return
  const ext = mimeToExtension(currentMime.value || 'image/png')
  const base = (sourceFileName.value || 'image').replace(/\.[^.]+$/, '')
  const filename = `${base}.${ext}`
  try {
    let saved = ''
    if (currentDataUrl.value.includes(';base64,')) {
      saved = await api.saveBase64FileDialog(filename, currentDataUrl.value)
    } else {
      const comma = currentDataUrl.value.indexOf(',')
      const text = comma >= 0 ? decodeURIComponent(currentDataUrl.value.slice(comma + 1)) : currentDataUrl.value
      saved = await api.saveTextFileDialog(filename, text)
    }
    if (saved) {
      copyTip.value = `✓ 已保存 ${filename}`
      if (copyTimer) clearTimeout(copyTimer)
      copyTimer = setTimeout(() => {
        copyTip.value = ''
      }, 2400)
    }
  } catch (err) {
    parseError.value = `保存图片失败：${err instanceof Error ? err.message : String(err)}`
  }
}

watch([outputFormat, quality], () => {
  if (canReencode.value) {
    void reencodeFromSource()
  }
})

watch(displayMode, () => {
  if (currentDataUrl.value) {
    syncTextareaFromDataUrl(currentDataUrl.value)
  }
})

onMounted(() => {
  window.addEventListener('paste', onWindowPaste)
})

onBeforeUnmount(() => {
  window.removeEventListener('paste', onWindowPaste)
  if (copyTimer) clearTimeout(copyTimer)
})
</script>

<template>
  <section class="flex-1 flex flex-col min-w-0 min-h-0 overflow-hidden">
    <input
      ref="fileInputRef"
      type="file"
      accept="image/*,.svg,.ico"
      class="hidden"
      @change="onFileInputChange"
    />

    <!-- Top Action Toolbar -->
    <div
      class="px-4 py-2.5 border-b flex flex-wrap items-center justify-between gap-2 shrink-0 select-none"
      style="background: var(--gk-canvas); border-color: var(--gk-divider);"
    >
      <div class="flex flex-wrap items-center gap-2">
        <button
          type="button"
          class="px-3 py-1 rounded text-xs font-semibold cursor-pointer inline-flex items-center gap-1.5"
          style="background: var(--gk-blue); color: #fff;"
          @click="triggerFilePicker"
        >
          <span>选择图片</span>
        </button>

        <div
          v-if="canReencode"
          class="flex items-center gap-1.5 pl-2 border-l text-xs"
          style="border-color: var(--gk-divider);"
        >
          <span style="color: var(--gk-muted);">输出格式</span>
          <select
            v-model="outputFormat"
            class="px-2 py-1 rounded border text-xs cursor-pointer focus:outline-none"
            style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text);"
          >
            <option value="original">保持原格式</option>
            <option value="image/png">PNG（无损）</option>
            <option value="image/webp">WebP（更小体积）</option>
            <option value="image/jpeg">JPEG（白底压缩）</option>
          </select>

          <template v-if="isLossyFormat">
            <span class="ml-1" style="color: var(--gk-muted);">质量</span>
            <input
              v-model.number="quality"
              type="range"
              min="10"
              max="100"
              step="2"
              class="w-24 accent-[var(--gk-teal)] cursor-pointer"
            />
            <span class="font-mono-code w-9" style="color: var(--gk-teal);">{{ quality }}%</span>
          </template>

          <span
            v-if="sizeChangeHint"
            class="px-1.5 py-0.5 rounded font-mono-code text-[11px]"
            style="background: rgba(56,161,105,0.16); color: var(--gk-green);"
          >
            {{ sizeChangeHint }}
          </span>
        </div>
      </div>

      <div class="flex items-center gap-1.5 text-xs">
        <span class="hidden lg:inline mr-1" style="color: var(--gk-dim);">
          支持拖拽图片或直接粘贴剪贴板截图 (⌘/Ctrl+V)
        </span>
        <button
          type="button"
          class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
          style="border: 1px solid var(--gk-border); color: var(--gk-text);"
          :disabled="!currentDataUrl"
          @click="downloadImage"
        >
          下载图片
        </button>
        <button
          type="button"
          class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
          style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
          @click="clearAll"
        >
          清空
        </button>
      </div>
    </div>

    <!-- Error Strip -->
    <div
      v-if="parseError"
      class="px-4 py-2 border-b text-xs shrink-0"
      style="background: rgba(229,83,75,0.14); border-color: rgba(229,83,75,0.45); color: #ff9b95;"
    >
      ⚠ {{ parseError }}
    </div>

    <!-- Main Split Workspace: Left Image Preview / Dropzone | Right Base64 Output & Reverse Decode -->
    <div class="flex-1 grid grid-cols-1 lg:grid-cols-2 min-h-0 overflow-hidden">
      <!-- Left: Image Dropzone & Checkerboard Preview -->
      <div
        class="flex flex-col min-h-0 border-r overflow-hidden"
        style="border-color: var(--gk-border);"
        @dragenter.prevent="dragActive = true"
        @dragover.prevent="dragActive = true"
        @dragleave.prevent="dragActive = false"
        @drop.prevent="onDrop"
      >
        <div
          class="px-3.5 py-2 border-b flex items-center justify-between gap-2 text-xs shrink-0 select-none"
          style="background: var(--gk-left); border-color: var(--gk-divider);"
        >
          <span class="font-medium truncate" style="color: var(--gk-text);">
            {{ sourceFileName || '图片预览 / 拖入区域' }}
          </span>
          <div class="flex items-center gap-1 shrink-0">
            <button
              type="button"
              class="px-2 py-0.5 rounded text-[11px] cursor-pointer"
              :style="previewBg === 'checker' ? 'background: var(--gk-select); color: var(--gk-text);' : 'color: var(--gk-muted);'"
              @click="previewBg = 'checker'"
            >
              透明网格
            </button>
            <button
              type="button"
              class="px-2 py-0.5 rounded text-[11px] cursor-pointer"
              :style="previewBg === 'dark' ? 'background: var(--gk-select); color: var(--gk-text);' : 'color: var(--gk-muted);'"
              @click="previewBg = 'dark'"
            >
              深底
            </button>
            <button
              type="button"
              class="px-2 py-0.5 rounded text-[11px] cursor-pointer"
              :style="previewBg === 'light' ? 'background: var(--gk-select); color: var(--gk-text);' : 'color: var(--gk-muted);'"
              @click="previewBg = 'light'"
            >
              浅底
            </button>
          </div>
        </div>

        <!-- Empty Dropzone -->
        <div
          v-if="!currentDataUrl"
          class="flex-1 flex flex-col items-center justify-center p-8 text-center cursor-pointer transition-colors"
          :style="{
            background: dragActive ? 'rgba(63,182,198,0.12)' : 'var(--gk-canvas)',
            outline: dragActive ? '2px dashed var(--gk-teal)' : 'none',
            outlineOffset: '-12px'
          }"
          @click="triggerFilePicker"
        >
          <div
            class="w-14 h-14 rounded-2xl flex items-center justify-center mb-3"
            style="background: rgba(63,182,198,0.14); color: var(--gk-teal);"
          >
            <svg class="w-7 h-7" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
              <rect x="3" y="3" width="18" height="18" rx="2" />
              <circle cx="8.5" cy="8.5" r="1.5" />
              <path d="m21 15-5-5L5 21" />
            </svg>
          </div>
          <div class="text-sm font-semibold" style="color: var(--gk-text);">
            拖拽图片到这里，或点击选择本地图片
          </div>
          <div class="text-xs mt-1.5 max-w-sm leading-relaxed" style="color: var(--gk-muted);">
            支持 PNG / JPG / WebP / GIF / SVG / ICO；也可以直接按 <kbd class="font-mono-code px-1 rounded" style="background: var(--gk-inset); border: 1px solid var(--gk-border);">⌘/Ctrl+V</kbd> 粘贴截图，或在右侧粘贴 Base64 反向预览图片。
          </div>
        </div>

        <!-- Loaded Image Canvas -->
        <div
          v-else
          class="flex-1 min-h-0 flex items-center justify-center p-6 overflow-auto relative"
          :class="previewBg === 'checker' ? 'b64-checkerboard' : ''"
          :style="
            previewBg === 'dark'
              ? 'background: #12151c;'
              : previewBg === 'light'
                ? 'background: #f5f7fa;'
                : undefined
          "
        >
          <img
            :src="currentDataUrl"
            :alt="sourceFileName || 'preview'"
            class="max-w-full max-h-full object-contain rounded shadow-md"
          />
          <div
            v-if="dragActive"
            class="absolute inset-3 rounded-xl border-2 border-dashed flex items-center justify-center text-sm font-semibold"
            style="background: rgba(15, 23, 42, 0.72); border-color: var(--gk-teal); color: var(--gk-teal);"
          >
            松开鼠标替换为新图片
          </div>
        </div>

        <!-- Image Metadata Footer -->
        <div
          v-if="currentDataUrl"
          class="px-3.5 py-2 border-t flex flex-wrap items-center justify-between gap-2 text-xs font-mono-code shrink-0"
          style="background: var(--gk-left); border-color: var(--gk-divider); color: var(--gk-muted);"
        >
          <div class="flex flex-wrap items-center gap-3">
            <span>{{ currentMime || 'image' }}</span>
            <span v-if="imgWidth && imgHeight">{{ imgWidth }} × {{ imgHeight }} px</span>
            <span>图片 {{ formatByteSize(currentBytes) }}</span>
          </div>
          <span style="color: var(--gk-teal);">
            Base64 {{ base64CharCount.toLocaleString() }} 字符 ({{ formatByteSize(currentDataUrl.length) }})
          </span>
        </div>
      </div>

      <!-- Right: Base64 Textarea & One-Click Copy Formats -->
      <div class="flex flex-col min-h-0 overflow-hidden">
        <div
          class="px-3.5 py-2 border-b flex flex-wrap items-center justify-between gap-2 text-xs shrink-0 select-none"
          style="background: var(--gk-left); border-color: var(--gk-divider);"
        >
          <div class="flex items-center gap-2">
            <span class="font-medium" style="color: var(--gk-text);">Base64 编码</span>
            <div
              class="flex items-center p-0.5 rounded border text-[11px]"
              style="background: var(--gk-inset); border-color: var(--gk-border);"
            >
              <button
                type="button"
                class="px-2 py-0.5 rounded cursor-pointer transition-colors"
                :style="displayMode === 'dataUrl' ? 'background: var(--gk-toolbar); color: var(--gk-text); font-weight: 600;' : 'color: var(--gk-muted);'"
                @click="displayMode = 'dataUrl'"
              >
                Data URL
              </button>
              <button
                type="button"
                class="px-2 py-0.5 rounded cursor-pointer transition-colors"
                :style="displayMode === 'raw' ? 'background: var(--gk-toolbar); color: var(--gk-text); font-weight: 600;' : 'color: var(--gk-muted);'"
                @click="displayMode = 'raw'"
              >
                纯 Base64
              </button>
            </div>
            <span v-if="copyTip" class="font-medium" style="color: var(--gk-green);">{{ copyTip }}</span>
          </div>

          <div class="flex flex-wrap items-center gap-1.5">
            <button
              type="button"
              class="px-2 py-0.5 rounded text-[11px] font-medium cursor-pointer disabled:opacity-40"
              style="background: var(--gk-blue); color: #fff;"
              :disabled="!currentDataUrl"
              @click="copyDataUrl"
            >
              复制 Data URL
            </button>
            <button
              type="button"
              class="px-2 py-0.5 rounded text-[11px] hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
              style="border: 1px solid var(--gk-border); color: var(--gk-text);"
              :disabled="!currentDataUrl"
              @click="copyRawBase64"
            >
              纯 Base64
            </button>
            <button
              type="button"
              class="px-2 py-0.5 rounded text-[11px] hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
              style="border: 1px solid var(--gk-border); color: var(--gk-teal);"
              :disabled="!currentDataUrl"
              @click="copyImgTag"
            >
              &lt;img&gt;
            </button>
            <button
              type="button"
              class="px-2 py-0.5 rounded text-[11px] hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
              style="border: 1px solid var(--gk-border); color: #d8b4fe;"
              :disabled="!currentDataUrl"
              @click="copyCssBg"
            >
              CSS url()
            </button>
          </div>
        </div>

        <textarea
          :value="textValue"
          spellcheck="false"
          placeholder="选择或拖入图片后将自动生成 Base64；也可以直接在这里粘贴 data:image/...、纯 Base64、CSS url() 或 <img src=...> 反向预览并下载图片..."
          class="flex-1 w-full p-3.5 font-mono-code text-xs leading-relaxed resize-none focus:outline-none break-all"
          style="background: var(--gk-canvas); color: var(--gk-text);"
          @input="onTextareaInput"
        />
      </div>
    </div>
  </section>
</template>

<style scoped>
.b64-checkerboard {
  background-color: var(--gk-canvas);
  background-image:
    linear-gradient(45deg, rgba(148, 163, 184, 0.16) 25%, transparent 25%),
    linear-gradient(-45deg, rgba(148, 163, 184, 0.16) 25%, transparent 25%),
    linear-gradient(45deg, transparent 75%, rgba(148, 163, 184, 0.16) 75%),
    linear-gradient(-45deg, transparent 75%, rgba(148, 163, 184, 0.16) 75%);
  background-size: 20px 20px;
  background-position: 0 0, 0 10px, 10px -10px, -10px 0;
}
</style>
