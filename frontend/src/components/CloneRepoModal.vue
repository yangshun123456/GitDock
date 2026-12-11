<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import * as api from '../api/wails'
import type { CloneProgressEvent } from '../api/wails'
import { useWorkspaceStore } from '../stores/workspace'

const props = defineProps<{
  open: boolean
}>()

const emit = defineEmits<{
  (e: 'close'): void
}>()

const ws = useWorkspaceStore()

const repoUrl = ref('')
const parentDir = ref('')
const folderName = ref('')
const folderNameTouched = ref(false)
const branch = ref('')
const cloning = ref(false)
const cloneDone = ref(false)
const errorMsg = ref('')
const errorRaw = ref('')
const progress = ref<CloneProgressEvent | null>(null)
const progressLogs = ref<string[]>([])
const logBoxRef = ref<HTMLElement | null>(null)
const elapsedSec = ref(0)
let elapsedTimer: ReturnType<typeof setInterval> | null = null
let offProgress: (() => void) | null = null

const cloneSteps = [
  { id: 1, label: '连接远端' },
  { id: 2, label: '下载数据' },
  { id: 3, label: '解压检出' },
  { id: 4, label: '打开仓库' }
]

const currentStep = computed(() => progress.value?.step || 1)
const displayPercent = computed(() => {
  if (!progress.value) return 0
  if (progress.value.overallPercent >= 0) return Math.min(100, progress.value.overallPercent)
  if (progress.value.percent >= 0) return Math.min(100, progress.value.percent)
  return -1
})

function appendProgressLog(rawLine: string) {
  const line = rawLine.trim()
  if (!line) return
  const colonIdx = line.indexOf(':')
  const prefix = colonIdx > 0 && colonIdx < 36 ? line.slice(0, colonIdx + 1) : ''
  const last = progressLogs.value[progressLogs.value.length - 1]
  if (prefix && last && last.startsWith(prefix)) {
    progressLogs.value[progressLogs.value.length - 1] = line
  } else if (last !== line) {
    progressLogs.value.push(line)
    if (progressLogs.value.length > 40) {
      progressLogs.value.shift()
    }
  }
  void nextTick(() => {
    if (logBoxRef.value) {
      logBoxRef.value.scrollTop = logBoxRef.value.scrollHeight
    }
  })
}

function startElapsedTimer() {
  stopElapsedTimer()
  const startedAt = Date.now()
  elapsedSec.value = 0
  elapsedTimer = setInterval(() => {
    elapsedSec.value = Number(((Date.now() - startedAt) / 1000).toFixed(1))
  }, 200)
}

function stopElapsedTimer() {
  if (elapsedTimer) {
    clearInterval(elapsedTimer)
    elapsedTimer = null
  }
}

function suggestDirName(url: string): string {
  let s = url.trim()
  if (!s) return ''
  const qIdx = s.search(/[?#]/)
  if (qIdx >= 0) s = s.slice(0, qIdx)
  s = s.replace(/[/\\]+$/, '')
  if (s.toLowerCase().endsWith('.git')) {
    s = s.slice(0, -4)
  }
  s = s.replace(/[/\\]+$/, '')
  const sepIdx = Math.max(s.lastIndexOf('/'), s.lastIndexOf(':'), s.lastIndexOf('\\'))
  if (sepIdx >= 0 && sepIdx + 1 < s.length) {
    s = s.slice(sepIdx + 1)
  }
  s = s.trim()
  return s === '.' || s === '..' ? '' : s
}

watch(repoUrl, (val) => {
  if (!folderNameTouched.value) {
    folderName.value = suggestDirName(val)
  }
})

const fullTargetPath = computed(() => {
  const p = parentDir.value.trim().replace(/[/\\]+$/, '')
  const f = folderName.value.trim()
  if (!p) return ''
  if (!f) return p
  const sep = p.includes('\\') && !p.includes('/') ? '\\' : '/'
  return `${p}${sep}${f}`
})

const canSubmit = computed(() => Boolean(repoUrl.value.trim() && parentDir.value.trim() && !cloning.value))

async function browseParentDir() {
  if (cloning.value) return
  try {
    const dir = await api.pickCloneDirectory()
    if (dir) {
      parentDir.value = dir
    }
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : String(err)
  }
}

async function submitClone() {
  if (!canSubmit.value) return
  cloning.value = true
  cloneDone.value = false
  errorMsg.value = ''
  errorRaw.value = ''
  progressLogs.value = []
  const trimmedUrl = repoUrl.value.trim()
  progress.value = {
    repoUrl: trimmedUrl,
    stage: '正在连接远端仓库...',
    step: 1,
    percent: -1,
    overallPercent: 3,
    detail: trimmedUrl,
    rawLine: ''
  }
  appendProgressLog(`$ git clone --progress ${trimmedUrl}`)
  startElapsedTimer()

  try {
    const res = await api.cloneRepository(
      trimmedUrl,
      parentDir.value.trim(),
      folderName.value.trim(),
      branch.value.trim()
    )
    if (!res.success) {
      errorMsg.value = res.message || '克隆仓库失败'
      errorRaw.value = (res.stderr || res.stdout || '').trim()
      return
    }
    progress.value = {
      repoUrl: trimmedUrl,
      stage: '克隆完成，正在加载仓库提交图谱与文件...',
      step: 4,
      percent: 100,
      overallPercent: 98,
      detail: res.repoPath,
      rawLine: ''
    }
    appendProgressLog(`✓ 已克隆至 ${res.repoPath}，正在打开工作台...`)
    await ws.openRepo(res.repoPath)
    cloneDone.value = true
    progress.value = {
      repoUrl: trimmedUrl,
      stage: '克隆并打开完成',
      step: 4,
      percent: 100,
      overallPercent: 100,
      detail: res.repoPath,
      rawLine: ''
    }
    ws.showNotice({
      type: 'success',
      message: `已成功克隆并打开仓库：${res.repoPath}`
    })
    await new Promise((resolve) => setTimeout(resolve, 420))
    emit('close')
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : String(err)
  } finally {
    stopElapsedTimer()
    cloning.value = false
    cloneDone.value = false
  }
}

function onKeydown(ev: KeyboardEvent) {
  if (ev.key === 'Escape' && props.open && !cloning.value) {
    ev.stopPropagation()
    emit('close')
  }
}

onMounted(() => {
  offProgress = api.onCloneProgress((ev) => {
    if (!cloning.value) return
    progress.value = ev
    if (ev.rawLine) {
      appendProgressLog(ev.rawLine)
    } else if (ev.stage) {
      appendProgressLog(`${ev.stage}${ev.detail ? ` — ${ev.detail}` : ''}`)
    }
  })
})

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      repoUrl.value = ''
      parentDir.value = ws.defaultScanDir || ws.envInfo?.defaultScanDir || ''
      folderName.value = ''
      folderNameTouched.value = false
      branch.value = ''
      errorMsg.value = ''
      errorRaw.value = ''
      progress.value = null
      progressLogs.value = []
      cloneDone.value = false
      elapsedSec.value = 0
      window.addEventListener('keydown', onKeydown)
    } else {
      window.removeEventListener('keydown', onKeydown)
    }
  },
  { immediate: true }
)

onBeforeUnmount(() => {
  stopElapsedTimer()
  window.removeEventListener('keydown', onKeydown)
  if (offProgress) {
    offProgress()
    offProgress = null
  }
})
</script>

<template>
  <div
    v-if="open"
    class="fixed inset-0 z-50 flex items-center justify-center p-4"
    style="background: rgba(0, 0, 0, 0.58); backdrop-filter: blur(3px);"
    @click.self="!cloning && emit('close')"
  >
    <form
      class="w-full max-w-xl rounded-xl border shadow-2xl overflow-hidden flex flex-col"
      style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
      @submit.prevent="submitClone"
    >
      <!-- Header -->
      <div
        class="px-5 py-3.5 border-b flex items-center justify-between gap-3 shrink-0"
        style="background: var(--gk-toolbar); border-color: var(--gk-border);"
      >
        <div class="flex items-center gap-2.5 min-w-0">
          <span
            class="w-7 h-7 rounded-lg flex items-center justify-center shrink-0"
            style="background: rgba(63, 182, 198, 0.18); color: var(--gk-teal);"
          >
            <svg class="w-4 h-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M12 3v12m0 0-4-4m4 4 4-4" />
              <path d="M4 17v2a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-2" />
            </svg>
          </span>
          <span class="text-sm font-semibold">导入 Git 链接并自动克隆仓库</span>
        </div>

        <button
          type="button"
          class="w-7 h-7 rounded flex items-center justify-center hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
          style="color: var(--gk-muted);"
          :disabled="cloning"
          title="关闭"
          @click="emit('close')"
        >
          ✕
        </button>
      </div>

      <!-- Form Body -->
      <div class="p-5 space-y-4">
        <div class="space-y-1.5">
          <label class="block text-xs font-medium" style="color: var(--gk-muted);">
            Git 仓库链接 <span style="color: var(--gk-red);">*</span>
          </label>
          <input
            v-model="repoUrl"
            type="text"
            autofocus
            :disabled="cloning"
            placeholder="例如：https://github.com/user/repo.git 或 git@github.com:user/repo.git"
            class="w-full px-3 py-2 rounded-lg border font-mono-code text-[13px] focus:outline-none disabled:opacity-55"
            style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text);"
          />
        </div>

        <div class="space-y-1.5">
          <label class="block text-xs font-medium" style="color: var(--gk-muted);">
            存放父目录 <span style="color: var(--gk-red);">*</span>
          </label>
          <div class="flex gap-2">
            <input
              v-model="parentDir"
              type="text"
              :disabled="cloning"
              placeholder="选择本地工作区目录..."
              class="flex-1 min-w-0 px-3 py-2 rounded-lg border font-mono-code text-[13px] focus:outline-none disabled:opacity-55"
              style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text);"
            />
            <button
              type="button"
              class="px-3.5 py-2 rounded-lg border text-xs font-medium hover:bg-[var(--gk-hover)] cursor-pointer shrink-0 disabled:opacity-45"
              style="border-color: var(--gk-border); color: var(--gk-text);"
              :disabled="cloning"
              @click="browseParentDir"
            >
              浏览...
            </button>
          </div>
        </div>

        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <div class="space-y-1.5">
            <label class="block text-xs font-medium" style="color: var(--gk-muted);">文件夹名称</label>
            <input
              v-model="folderName"
              type="text"
              :disabled="cloning"
              placeholder="自动从链接提取"
              class="w-full px-3 py-2 rounded-lg border font-mono-code text-[13px] focus:outline-none disabled:opacity-55"
              style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text);"
              @input="folderNameTouched = true"
            />
          </div>

          <div class="space-y-1.5">
            <label class="block text-xs font-medium" style="color: var(--gk-muted);">指定分支（可选）</label>
            <input
              v-model="branch"
              type="text"
              :disabled="cloning"
              placeholder="留空则克隆默认分支"
              class="w-full px-3 py-2 rounded-lg border font-mono-code text-[13px] focus:outline-none disabled:opacity-55"
              style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text);"
            />
          </div>
        </div>

        <div
          v-if="fullTargetPath"
          class="px-3 py-2 rounded-lg border text-xs font-mono-code truncate"
          style="background: var(--gk-inset); border-color: var(--gk-divider); color: var(--gk-muted);"
          :title="fullTargetPath"
        >
          克隆路径：{{ fullTargetPath }}
        </div>

        <!-- Error Box -->
        <div
          v-if="errorMsg"
          class="p-3 rounded-lg border text-xs space-y-1.5"
          style="background: rgba(229,83,75,0.12); border-color: rgba(229,83,75,0.45); color: #ffb4ae;"
        >
          <div class="font-medium">{{ errorMsg }}</div>
          <pre
            v-if="errorRaw && errorRaw !== errorMsg"
            class="font-mono-code text-[11.5px] whitespace-pre-wrap overflow-x-auto max-h-28 pt-1 opacity-90"
          >{{ errorRaw }}</pre>
        </div>
      </div>

      <!-- Live Clone Progress Panel -->
      <div
        v-if="cloning || progressLogs.length > 0"
        class="px-5 py-3.5 border-t space-y-2.5 shrink-0"
        style="border-color: var(--gk-border); background: var(--gk-inset);"
      >
        <!-- 4-Step Stepper -->
        <div class="grid grid-cols-4 gap-1.5 text-[11px]">
          <div
            v-for="st in cloneSteps"
            :key="st.id"
            class="flex items-center gap-1.5 px-2 py-1 rounded border"
            :style="
              cloneDone || currentStep > st.id
                ? 'border-color: rgba(56,161,105,0.45); background: rgba(56,161,105,0.12); color: var(--gk-green);'
                : currentStep === st.id && cloning
                  ? 'border-color: rgba(25,198,200,0.5); background: rgba(25,198,200,0.12); color: var(--gk-teal);'
                  : 'border-color: var(--gk-divider); background: transparent; color: var(--gk-dim);'
            "
          >
            <span class="font-mono-code font-bold shrink-0">
              {{ cloneDone || currentStep > st.id ? '✓' : st.id }}
            </span>
            <span class="truncate font-medium">{{ st.label }}</span>
          </div>
        </div>

        <!-- Stage Title + Percent + Elapsed -->
        <div class="flex items-center justify-between gap-2 text-xs">
          <div class="flex items-center gap-2 min-w-0">
            <svg
              v-if="cloning && !cloneDone"
              class="w-3.5 h-3.5 animate-spin shrink-0"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              stroke-width="2.5"
              style="color: var(--gk-teal);"
            >
              <path d="M12 3a9 9 0 1 0 9 9" stroke-linecap="round" />
            </svg>
            <span v-else-if="cloneDone" class="font-bold shrink-0" style="color: var(--gk-green);">✓</span>
            <span class="font-semibold truncate" style="color: var(--gk-text);">
              {{ progress?.stage || '正在连接远端仓库...' }}
            </span>
          </div>
          <div class="flex items-center gap-2.5 shrink-0 font-mono-code">
            <span v-if="elapsedSec > 0" class="text-[11px]" style="color: var(--gk-dim);">
              {{ elapsedSec.toFixed(1) }}s
            </span>
            <span class="font-bold" :style="{ color: cloneDone ? 'var(--gk-green)' : 'var(--gk-teal)' }">
              {{ displayPercent >= 0 ? `${displayPercent}%` : '进行中...' }}
            </span>
          </div>
        </div>

        <!-- Smooth Overall Progress Bar -->
        <div class="h-2.5 rounded-full overflow-hidden" style="background: var(--gk-toolbar);">
          <div
            v-if="displayPercent >= 0"
            class="h-full rounded-full transition-all duration-200"
            :style="{
              width: `${Math.max(4, Math.min(100, displayPercent))}%`,
              background: cloneDone
                ? 'var(--gk-green)'
                : 'linear-gradient(90deg, var(--gk-blue), var(--gk-teal))'
            }"
          />
          <div
            v-else
            class="h-full w-1/3 rounded-full animate-pulse"
            style="background: linear-gradient(90deg, var(--gk-blue), var(--gk-teal));"
          />
        </div>

        <!-- Real-time Detail & Rolling Git Log -->
        <div
          v-if="progress?.detail"
          class="font-mono-code text-[11.5px] truncate"
          style="color: var(--gk-muted);"
          :title="progress.rawLine || progress.detail"
        >
          {{ progress.detail }}
        </div>

        <div
          v-if="progressLogs.length > 0"
          ref="logBoxRef"
          class="rounded-md border px-2.5 py-2 font-mono-code text-[11px] leading-relaxed max-h-24 overflow-y-auto space-y-0.5"
          style="background: var(--gk-canvas); border-color: var(--gk-divider); color: var(--gk-muted);"
        >
          <div v-for="(line, idx) in progressLogs" :key="idx" class="truncate" :title="line">
            {{ line }}
          </div>
        </div>
      </div>

      <!-- Footer -->
      <div
        class="px-5 py-3.5 border-t flex items-center justify-end gap-2.5 shrink-0"
        style="background: var(--gk-toolbar); border-color: var(--gk-border);"
      >
        <button
          type="button"
          class="px-4 py-1.5 rounded text-[13px] hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
          style="border: 1px solid var(--gk-border); color: var(--gk-text);"
          :disabled="cloning"
          @click="emit('close')"
        >
          取消
        </button>
        <button
          type="submit"
          class="px-4 py-1.5 rounded text-[13px] font-semibold cursor-pointer disabled:opacity-55 disabled:cursor-not-allowed inline-flex items-center gap-1.5"
          style="background: var(--gk-blue); color: #fff;"
          :disabled="!canSubmit"
        >
          <svg v-if="cloning" class="w-3.5 h-3.5 animate-spin shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5">
            <path d="M12 3a9 9 0 1 0 9 9" stroke-linecap="round" />
          </svg>
          <span>
            {{
              cloning
                ? cloneDone
                  ? '克隆完成 ✓'
                  : displayPercent >= 0
                    ? `克隆中 ${displayPercent}%`
                    : '克隆中...'
                : '开始克隆并打开'
            }}
          </span>
        </button>
      </div>
    </form>
  </div>
</template>
