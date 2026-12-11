<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import type { MergePreview, PushPreview, PushProgressEvent } from '../api/wails'
import { getFileIconSpec } from '../utils/fileIcons'

const props = defineProps<{
  open: boolean
  kind: 'push' | 'merge'
  loading: boolean
  executing?: boolean
  error: string
  pushPreview: PushPreview | null
  pushProgress?: PushProgressEvent | null
  mergePreview: MergePreview | null
  mergeNoFF?: boolean
  selectedRemote: string
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'confirm'): void
  (e: 'changeRemote', remote: string): void
  (e: 'updateMergeNoFF', value: boolean): void
}>()

const title = computed(() => (props.kind === 'push' ? '推送确认' : '合并确认'))

const activePreview = computed(() =>
  props.kind === 'push' ? props.pushPreview : props.mergePreview
)

const blockedReason = computed(() => activePreview.value?.blockedReason || '')
const warningText = computed(() => activePreview.value?.warning || '')
const commandText = computed(() => {
  const raw = activePreview.value?.command || ''
  if (props.kind === 'merge' && props.mergeNoFF && raw.startsWith('git merge ') && !raw.includes('--no-ff')) {
    return raw.replace('git merge ', 'git merge --no-ff ')
  }
  return raw
})

const commits = computed(() => activePreview.value?.commits || [])
const totalCommits = computed(() => activePreview.value?.totalCommits || 0)
const previewFiles = computed(() => activePreview.value?.files || [])
const fileFilter = ref('')

const filteredPreviewFiles = computed(() => {
  const q = fileFilter.value.trim().toLowerCase()
  if (!q) return previewFiles.value
  return previewFiles.value.filter(
    (f) => f.path.toLowerCase().includes(q) || (f.oldPath && f.oldPath.toLowerCase().includes(q))
  )
})

const showFilesSection = computed(() => {
  if (blockedReason.value) return false
  if (props.kind === 'push') {
    return Boolean(props.pushPreview)
  }
  return Boolean(props.mergePreview && !props.mergePreview.alreadyMerged)
})

function baseName(fp: string): string {
  const idx = fp.lastIndexOf('/')
  return idx >= 0 ? fp.slice(idx + 1) : fp
}

const canConfirm = computed(() => {
  if (props.loading || props.executing || props.error || blockedReason.value) {
    return false
  }
  if (props.kind === 'push') {
    return Boolean(props.pushPreview)
  }
  if (!props.mergePreview || props.mergePreview.alreadyMerged) {
    return false
  }
  return true
})

function statusBadgeColor(status: string): string {
  switch (status) {
    case 'A':
      return '#48bb78'
    case 'D':
      return '#f56565'
    case 'R':
    case 'C':
      return 'var(--gk-teal)'
    case 'M':
    default:
      return 'var(--gk-amber)'
  }
}

function handleKeydown(ev: KeyboardEvent) {
  if (ev.key === 'Escape' && props.open && !props.executing) {
    ev.stopPropagation()
    emit('close')
  }
}

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      fileFilter.value = ''
      window.addEventListener('keydown', handleKeydown)
    } else {
      window.removeEventListener('keydown', handleKeydown)
    }
  },
  { immediate: true }
)

onBeforeUnmount(() => {
  window.removeEventListener('keydown', handleKeydown)
})
</script>

<template>
  <div
    v-if="open"
    class="fixed inset-0 z-50 flex items-center justify-center p-4"
    style="background: rgba(0, 0, 0, 0.58); backdrop-filter: blur(3px);"
    @click.self="!executing && emit('close')"
  >
    <div
      class="w-full max-w-2xl rounded-xl border shadow-2xl overflow-hidden flex flex-col max-h-[86vh]"
      style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
    >
      <!-- Header -->
      <div
        class="px-5 py-3.5 border-b flex items-center justify-between gap-3 shrink-0"
        style="border-color: var(--gk-border); background: var(--gk-toolbar);"
      >
        <div class="flex items-center gap-2.5 min-w-0">
          <span
            class="w-7 h-7 rounded-lg flex items-center justify-center shrink-0"
            :style="{
              background: kind === 'push' ? 'rgba(76, 139, 245, 0.16)' : 'rgba(63, 182, 198, 0.16)',
              color: kind === 'push' ? 'var(--gk-blue)' : 'var(--gk-teal)'
            }"
          >
            <svg v-if="kind === 'push'" class="w-4 h-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <path d="M12 19V5M5 12l7-7 7 7" />
            </svg>
            <svg v-else class="w-4 h-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <circle cx="6" cy="6" r="2.5" />
              <circle cx="6" cy="18" r="2.5" />
              <circle cx="18" cy="12" r="2.5" />
              <path d="M6 8.5v7M8.5 18C12.5 18 13.5 12 15.5 12" />
            </svg>
          </span>
          <span class="text-base font-semibold truncate">{{ title }}</span>
          <span
            v-if="kind === 'push' && pushPreview && !blockedReason"
            class="px-2 py-0.5 rounded text-[11.5px] font-medium shrink-0"
            :style="{
              background: pushPreview.isNewUpstream ? 'rgba(177, 92, 230, 0.16)' : 'rgba(76, 139, 245, 0.14)',
              color: pushPreview.isNewUpstream ? '#d29bff' : 'var(--gk-blue)'
            }"
          >
            {{ pushPreview.isNewUpstream ? '新分支关联 (-u)' : '同步到上游' }}
          </span>
          <span
            v-if="kind === 'merge' && mergePreview && !blockedReason"
            class="px-2 py-0.5 rounded text-[11.5px] font-medium shrink-0"
            :style="{
              background: mergePreview.alreadyMerged
                ? 'rgba(154, 163, 180, 0.16)'
                : mergePreview.isFastForward
                  ? 'rgba(56, 161, 105, 0.18)'
                  : 'rgba(226, 164, 59, 0.18)',
              color: mergePreview.alreadyMerged
                ? 'var(--gk-muted)'
                : mergePreview.isFastForward
                  ? '#68d391'
                  : 'var(--gk-amber)'
            }"
          >
            {{
              mergePreview.alreadyMerged
                ? '已包含无需合并'
                : mergeNoFF
                  ? '保留合并轨迹 (--no-ff)'
                  : mergePreview.isFastForward
                    ? '快进合并 (Fast-Forward)'
                    : '三方合并 (3-Way)'
            }}
          </span>
        </div>

        <button
          type="button"
          class="w-7 h-7 rounded flex items-center justify-center hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
          style="color: var(--gk-muted);"
          :disabled="executing"
          title="关闭"
          @click="emit('close')"
        >
          ✕
        </button>
      </div>

      <!-- Body -->
      <div class="p-5 space-y-4 overflow-y-auto flex-1">
        <!-- Loading -->
        <div
          v-if="loading && !activePreview"
          class="py-10 text-center text-[13.5px]"
          style="color: var(--gk-muted);"
        >
          正在分析待{{ kind === 'push' ? '推送' : '合并' }}的提交与变更内容...
        </div>

        <!-- Fatal Error -->
        <div
          v-else-if="error"
          class="p-3.5 rounded-lg border text-[13.5px] leading-relaxed"
          style="background: rgba(229, 83, 75, 0.12); border-color: rgba(229, 83, 75, 0.45); color: #ffb4ae;"
        >
          {{ error }}
        </div>

        <!-- Loaded Preview -->
        <template v-else-if="activePreview">
          <!-- Direction & Remote Picker -->
          <div
            class="p-3.5 rounded-lg border flex flex-wrap items-center justify-between gap-3"
            style="background: var(--gk-inset); border-color: var(--gk-border);"
          >
            <div class="flex items-center flex-wrap gap-2 text-[13.5px]">
              <template v-if="kind === 'push' && pushPreview">
                <span class="px-2.5 py-1 rounded font-medium font-mono-code" style="background: rgba(76, 139, 245, 0.16); color: #8ab4ff;">
                  {{ pushPreview.currentBranch || 'HEAD' }}
                </span>
                <span style="color: var(--gk-muted);">→</span>
                <span class="px-2.5 py-1 rounded font-medium font-mono-code" style="background: rgba(63, 182, 198, 0.14); color: var(--gk-teal);">
                  {{ pushPreview.targetRef || pushPreview.targetRemote || '未配置远端' }}
                </span>
              </template>

              <template v-else-if="kind === 'merge' && mergePreview">
                <span class="px-2.5 py-1 rounded font-medium font-mono-code" style="background: rgba(63, 182, 198, 0.14); color: var(--gk-teal);">
                  {{ mergePreview.sourceBranch }}
                </span>
                <span style="color: var(--gk-muted);">合并到 →</span>
                <span class="px-2.5 py-1 rounded font-medium font-mono-code" style="background: rgba(76, 139, 245, 0.16); color: #8ab4ff;">
                  {{ mergePreview.targetBranch }}
                </span>
              </template>
            </div>

            <!-- Remote Switcher for unlinked branch with multiple remotes -->
            <div
              v-if="kind === 'push' && pushPreview && pushPreview.isNewUpstream && pushPreview.remotes.length > 1"
              class="flex items-center gap-2 text-[13px]"
            >
              <span style="color: var(--gk-muted);">目标远端：</span>
              <select
                :value="selectedRemote || pushPreview.targetRemote"
                :disabled="loading || executing"
                class="px-2.5 py-1 rounded border text-[13px] outline-none cursor-pointer"
                style="background: var(--gk-toolbar); border-color: var(--gk-border); color: var(--gk-text);"
                @change="emit('changeRemote', ($event.target as HTMLSelectElement).value)"
              >
                <option v-for="r in pushPreview.remotes" :key="r" :value="r">
                  {{ r }}
                </option>
              </select>
            </div>
          </div>

          <!-- Merge --no-ff Option -->
          <label
            v-if="kind === 'merge' && mergePreview && !blockedReason && !mergePreview.alreadyMerged"
            class="p-3 rounded-lg border flex items-start gap-2.5 cursor-pointer select-none transition-colors hover:bg-[var(--gk-hover)]"
            style="background: var(--gk-inset); border-color: var(--gk-border);"
          >
            <input
              type="checkbox"
              class="mt-0.5 accent-[#3fb6c6] cursor-pointer"
              :checked="Boolean(mergeNoFF)"
              @change="emit('updateMergeNoFF', ($event.target as HTMLInputElement).checked)"
            />
            <div class="space-y-0.5 min-w-0">
              <div class="text-[13px] font-medium" style="color: var(--gk-text);">
                保留分支合并记录 (<code class="font-mono-code text-xs" style="color: var(--gk-teal);">--no-ff</code>)
              </div>
              <div class="text-xs" style="color: var(--gk-muted);">
                即使可以快进合并也生成双父节点合并提交，在提交图谱中清晰保留分支的分叉与合入曲线。
              </div>
            </div>
          </label>

          <!-- Blocked Reason -->
          <div
            v-if="blockedReason"
            class="p-3.5 rounded-lg border text-[13.5px] leading-relaxed"
            style="background: rgba(229, 83, 75, 0.12); border-color: rgba(229, 83, 75, 0.45); color: #ffb4ae;"
          >
            {{ blockedReason }}
          </div>

          <!-- Warning Banner -->
          <div
            v-if="warningText && !blockedReason"
            class="p-3 rounded-lg border text-[13px] leading-relaxed flex items-start gap-2"
            style="background: rgba(226, 164, 59, 0.12); border-color: rgba(226, 164, 59, 0.45); color: #f6d38b;"
          >
            <span class="shrink-0 font-bold">!</span>
            <span>{{ warningText }}</span>
          </div>

          <!-- Command Preview -->
          <div v-if="commandText" class="space-y-1.5">
            <div class="text-[12.5px] font-medium" style="color: var(--gk-muted);">即将执行命令</div>
            <div
              class="px-3.5 py-2 rounded-lg border font-mono-code text-[13px] select-all overflow-x-auto"
              style="background: var(--gk-term); border-color: var(--gk-border); color: #a5d6ff;"
            >
              $ {{ commandText }}
            </div>
          </div>

          <!-- Pending / Incoming Commits -->
          <div v-if="!blockedReason" class="space-y-1.5">
            <div class="flex items-center justify-between text-[12.5px]">
              <span class="font-medium" style="color: var(--gk-muted);">
                {{ kind === 'push' ? '待推送提交' : '待合入提交' }}（共 {{ totalCommits }} 条）
              </span>
              <span v-if="totalCommits > commits.length" style="color: var(--gk-dim);">
                仅预览前 {{ commits.length }} 条
              </span>
            </div>
            <div
              class="rounded-lg border max-h-48 overflow-y-auto"
              style="background: var(--gk-inset); border-color: var(--gk-border);"
            >
              <div
                v-if="commits.length === 0"
                class="px-3.5 py-4 text-center text-[13px]"
                style="color: var(--gk-dim);"
              >
                {{ kind === 'push' ? '暂无待推送的新提交' : '暂无需要合入的新提交' }}
              </div>
              <div
                v-for="c in commits"
                :key="c.hash"
                class="px-3.5 py-2 flex items-start gap-2.5 text-[13px] border-b last:border-b-0 hover:bg-[var(--gk-hover)]"
                style="border-color: var(--gk-divider);"
              >
                <span
                  class="font-mono-code text-[12px] px-1.5 py-0.5 rounded shrink-0 mt-0.5"
                  style="background: rgba(63, 182, 198, 0.12); color: var(--gk-teal);"
                >
                  {{ c.shortHash }}
                </span>
                <div class="min-w-0 flex-1">
                  <div class="font-medium truncate" :title="c.subject">{{ c.subject }}</div>
                  <div class="text-[12px] truncate" style="color: var(--gk-dim);">
                    {{ c.author }} · {{ c.relativeTime }}
                  </div>
                </div>
              </div>
            </div>
          </div>

          <!-- Push / Merge Affected Files -->
          <div v-if="showFilesSection" class="space-y-1.5">
            <div class="flex items-center justify-between gap-2 text-[12.5px]">
              <span class="font-medium" style="color: var(--gk-muted);">
                {{ kind === 'push' ? '待推送文件' : '涉及变更文件' }}（共 {{ previewFiles.length }} 项）
              </span>
              <input
                v-if="previewFiles.length > 8"
                v-model="fileFilter"
                type="text"
                placeholder="筛选文件路径..."
                class="w-48 px-2 py-0.5 rounded border text-xs focus:outline-none"
                style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text);"
              />
            </div>
            <div
              class="rounded-lg border max-h-52 overflow-y-auto"
              style="background: var(--gk-inset); border-color: var(--gk-border);"
            >
              <div
                v-if="previewFiles.length === 0"
                class="px-3.5 py-4 text-center text-[13px]"
                style="color: var(--gk-dim);"
              >
                {{ kind === 'push' ? '暂无待推送的文件变更' : '本次合并无文件内容差异' }}
              </div>
              <div
                v-else-if="filteredPreviewFiles.length === 0"
                class="px-3.5 py-4 text-center text-[13px]"
                style="color: var(--gk-dim);"
              >
                未找到匹配「{{ fileFilter }}」的文件
              </div>
              <div
                v-for="f in filteredPreviewFiles"
                :key="f.path + ':' + f.status"
                class="px-3.5 py-1.5 flex items-center gap-2 text-[13px] border-b last:border-b-0 hover:bg-[var(--gk-hover)]"
                style="border-color: var(--gk-divider);"
              >
                <span
                  class="font-mono-code text-[12px] font-bold w-4 text-center shrink-0"
                  :style="{ color: statusBadgeColor(f.status) }"
                >
                  {{ f.status }}
                </span>
                <span
                  class="w-[18px] h-[18px] rounded-[4px] font-mono-code text-[10px] font-bold flex items-center justify-center shrink-0 leading-none select-none"
                  :style="{
                    background: getFileIconSpec(baseName(f.path)).pillBg,
                    color: getFileIconSpec(baseName(f.path)).pillFg
                  }"
                >
                  {{ getFileIconSpec(baseName(f.path)).badge }}
                </span>
                <span class="font-mono-code text-[12.5px] truncate" :title="f.oldPath ? `${f.oldPath} → ${f.path}` : f.path">
                  {{ f.oldPath ? `${f.oldPath} → ${f.path}` : f.path }}
                </span>
              </div>
            </div>
          </div>
        </template>
      </div>

      <!-- Live Push Progress Strip -->
      <div
        v-if="kind === 'push' && executing"
        class="px-5 py-3 border-t space-y-2 shrink-0"
        style="border-color: var(--gk-border); background: var(--gk-inset);"
      >
        <div class="flex items-center justify-between gap-2 text-xs">
          <div class="flex items-center gap-2 min-w-0">
            <svg class="w-3.5 h-3.5 animate-spin shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" style="color: var(--gk-teal);">
              <path d="M12 3a9 9 0 1 0 9 9" stroke-linecap="round" />
            </svg>
            <span class="font-semibold truncate" style="color: var(--gk-text);">
              {{ pushProgress?.stage || '正在连接远端仓库...' }}
            </span>
          </div>
          <span class="font-mono-code font-semibold shrink-0" style="color: var(--gk-teal);">
            {{ pushProgress && pushProgress.percent >= 0 ? `${pushProgress.percent}%` : '进行中...' }}
          </span>
        </div>

        <div class="h-2 rounded-full overflow-hidden" style="background: var(--gk-toolbar);">
          <div
            v-if="pushProgress && pushProgress.percent >= 0"
            class="h-full rounded-full transition-all duration-150"
            :style="{
              width: `${Math.max(4, Math.min(100, pushProgress.percent))}%`,
              background: 'linear-gradient(90deg, var(--gk-blue), var(--gk-teal))'
            }"
          />
          <div
            v-else
            class="h-full w-1/3 rounded-full animate-pulse"
            style="background: linear-gradient(90deg, var(--gk-blue), var(--gk-teal));"
          />
        </div>

        <div
          v-if="pushProgress?.detail || pushProgress?.rawLine"
          class="font-mono-code text-[11.5px] truncate"
          style="color: var(--gk-muted);"
          :title="pushProgress.rawLine || pushProgress.detail"
        >
          {{ pushProgress.detail || pushProgress.rawLine }}
        </div>
      </div>

      <!-- Footer -->
      <div
        class="px-5 py-3.5 border-t flex items-center justify-end gap-2.5 shrink-0"
        style="border-color: var(--gk-border); background: var(--gk-toolbar);"
      >
        <button
          type="button"
          class="px-4 py-1.5 rounded text-[13px] hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
          style="border: 1px solid var(--gk-border); color: var(--gk-text);"
          :disabled="executing"
          @click="emit('close')"
        >
          取消
        </button>
        <button
          type="button"
          class="px-4 py-1.5 rounded text-[13px] font-semibold cursor-pointer disabled:opacity-65 disabled:cursor-not-allowed inline-flex items-center gap-1.5"
          :style="{
            background: kind === 'push' ? 'var(--gk-blue)' : 'var(--gk-green-btn-active)',
            color: '#ffffff'
          }"
          :disabled="!canConfirm"
          @click="emit('confirm')"
        >
          <svg
            v-if="executing"
            class="w-3.5 h-3.5 animate-spin shrink-0"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="2.5"
          >
            <path d="M12 3a9 9 0 1 0 9 9" stroke-linecap="round" />
          </svg>
          <span>
            {{
              executing
                ? kind === 'push'
                  ? pushProgress && pushProgress.percent >= 0
                    ? `推送中 ${pushProgress.percent}%`
                    : '推送中...'
                  : '合并中...'
                : kind === 'push'
                  ? '确认推送'
                  : '确认合并'
            }}
          </span>
        </button>
      </div>
    </div>
  </div>
</template>
