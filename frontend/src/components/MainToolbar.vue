<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import * as api from '../api/wails'
import type { PullStrategy, WorktreeInfo } from '../api/wails'
import { useWorkspaceStore } from '../stores/workspace'
import { useProxyStore } from '../stores/proxy'
import ChevronIcon from './ChevronIcon.vue'
import type { OpenCreateWorktreePayload } from './TopRepoTabs.vue'

const props = defineProps<{
  aiOpen?: boolean
}>()

const emit = defineEmits<{
  (e: 'openPalette'): void
  (e: 'openCreateBranch'): void
  (e: 'openCreateWorktree', payload: OpenCreateWorktreePayload): void
  (e: 'openCreateStash'): void
  (e: 'requestSoftUndo'): void
  (e: 'requestPush'): void
  (e: 'openAiAssistant'): void
  (e: 'toggleRightPanel'): void
}>()

const ws = useWorkspaceStore()
const proxy = useProxyStore()

const showBranchMenu = ref(false)
const showPullMenu = ref(false)

const snap = computed(() => ws.activeSnapshot)
const tab = computed(() => ws.activeTab)
const activeView = computed(() => tab.value?.activeView || 'git')
const isNonGit = computed(() => Boolean(snap.value?.notGitRepo))

const localBranchMenuItems = computed(() =>
  (snap.value?.localBranches || []).map((branch) => ({
    branch,
    occupiedWt: branch.isCurrent ? null : ws.worktreeForBranch(branch.name, true)
  }))
)

function handleOpenCreateWorktree() {
  if (!ws.activeMainRepoPath || isNonGit.value) return
  showBranchMenu.value = false
  emit('openCreateWorktree', { mainRepoPath: ws.activeMainRepoPath })
}

function handleSelectLocalBranch(branchName: string, occupiedWt: WorktreeInfo | null) {
  showBranchMenu.value = false
  if (occupiedWt) {
    ws.showNotice({ type: 'info', message: `已切换到分支 ${branchName} 所在的 Worktree` })
    void ws.switchWorktree(ws.activeMainRepoPath, occupiedWt.path)
    return
  }
  void ws.runGitOp((r) => api.checkoutBranch(r, branchName))
}

function closeDropdowns() {
  showBranchMenu.value = false
  showPullMenu.value = false
}

onMounted(() => window.addEventListener('click', closeDropdowns))
onBeforeUnmount(() => window.removeEventListener('click', closeDropdowns))

interface PullOptionItem {
  id: PullStrategy
  label: string
  shortLabel: string
  cmd: string
  dividerAfter?: boolean
}

const pullOptions: PullOptionItem[] = [
  { id: 'fetch', label: '仅抓取远端 (Fetch All)', shortLabel: '抓取', cmd: 'git fetch --all --prune', dividerAfter: true },
  { id: 'default', label: '默认拉取 (Pull)', shortLabel: '拉取', cmd: 'git pull' },
  { id: 'ff-only', label: '仅快进 (Fast-Forward)', shortLabel: '拉取·快进', cmd: 'git pull --ff-only' },
  { id: 'rebase', label: '变基拉取 (Rebase)', shortLabel: '拉取·变基', cmd: 'git pull --rebase' },
  { id: 'merge', label: '合并拉取 (Merge)', shortLabel: '拉取·合并', cmd: 'git pull --no-rebase' }
]

const currentPullOption = computed(
  () => pullOptions.find((o) => o.id === ws.defaultPullStrategy) || pullOptions[1]
)

function executePullStrategy(strategy: PullStrategy) {
  showPullMenu.value = false
  if (strategy === 'fetch') {
    void ws.runGitOp((repo) => api.fetchRepo(repo), {
      suggestedCmd: 'git fetch --all --prune'
    })
    return
  }
  const opt = pullOptions.find((o) => o.id === strategy)
  void ws.runGitOp((repo) => api.pullRepo(repo, strategy), {
    suggestedCmd: opt?.cmd || 'git pull'
  })
}

function handlePrimaryPull() {
  executePullStrategy(ws.defaultPullStrategy)
}

function chooseDefaultPull(opt: PullOptionItem) {
  void ws.setDefaultPullStrategy(opt.id)
  ws.showNotice({ type: 'info', message: `已将默认拉取方式设为「${opt.label}」` }, 2500)
}

function handleStash() {
  emit('openCreateStash')
}

function handlePop() {
  const firstRef = snap.value?.stashes[0]?.ref || ''
  void ws.runGitOp((repo) => api.stashPop(repo, firstRef))
}

function toggleCodeView() {
  if (!tab.value) return
  if (tab.value.activeView === 'code') {
    ws.setActiveView('git')
  } else {
    ws.setActiveView('code')
  }
}
</script>

<template>
  <header
    class="min-h-[60px] py-1 shrink-0 flex items-center justify-between px-4 gap-3 select-none border-b overflow-visible"
    style="background: var(--gk-toolbar); border-color: var(--gk-border);"
  >
    <!-- Left: Stacked repository > branch breadcrumb -->
    <div class="flex items-center gap-2.5 min-w-0 flex-1">
      <div class="min-w-0">
        <div class="leading-tight" style="color: var(--gk-dim); font-size: var(--ui-font-xs);">仓库</div>
        <button
          type="button"
          class="flex items-center gap-1 font-semibold truncate cursor-pointer hover:opacity-85"
          style="color: var(--gk-text); font-size: var(--ui-font-lg);"
          @click="emit('openPalette')"
        >
          <span class="truncate max-w-[160px]">{{ tab?.repoName || '未选择仓库' }}</span>
          <ChevronIcon :expanded="true" size="sm" style="color: var(--gk-muted);" />
        </button>
      </div>

      <span class="self-end pb-0.5" style="color: var(--gk-dim); font-size: var(--ui-font-lg);">›</span>

      <div class="min-w-0 relative">
        <div class="leading-tight" style="color: var(--gk-dim); font-size: var(--ui-font-xs);">{{ isNonGit ? '模式' : '分支' }}</div>
        <button
          type="button"
          class="flex items-center gap-1 font-mono-code font-medium truncate cursor-pointer hover:opacity-85 disabled:opacity-60 disabled:cursor-default"
          :style="{ color: isNonGit ? 'var(--gk-amber)' : 'var(--gk-text)', fontSize: 'var(--ui-font)' }"
          :disabled="isNonGit"
          :title="isNonGit ? '普通文件夹模式（未初始化 Git）' : '切换本地分支'"
          @click.stop="showBranchMenu = !showBranchMenu; showPullMenu = false"
        >
          <span class="truncate max-w-[180px]">{{ isNonGit ? '未启用 Git' : snap?.currentBranch || '—' }}</span>
          <ChevronIcon v-if="!isNonGit" :expanded="true" size="sm" style="color: var(--gk-muted);" />
        </button>

        <div
          v-if="showBranchMenu && snap && !isNonGit"
          class="absolute left-0 top-full mt-1.5 w-80 rounded-lg border shadow-xl z-40 py-1 max-h-72 overflow-y-auto"
          style="background: var(--gk-right); border-color: var(--gk-border);"
          @click.stop
        >
          <div class="px-3 py-2 flex items-center justify-between gap-2 border-b" style="border-color: var(--gk-divider);">
            <span class="text-xs shrink-0" style="color: var(--gk-muted);">切换本地分支</span>
            <div class="flex items-center gap-2.5 shrink-0">
              <button
                type="button"
                class="text-xs font-medium hover:underline cursor-pointer whitespace-nowrap"
                style="color: var(--gk-teal);"
                @click="showBranchMenu = false; emit('openCreateBranch')"
              >
                + 新建分支
              </button>
              <button
                type="button"
                class="text-xs font-medium hover:underline cursor-pointer whitespace-nowrap disabled:opacity-40 disabled:cursor-default"
                style="color: var(--gk-teal);"
                :disabled="!ws.activeMainRepoPath"
                title="新建独立 Worktree 工作区"
                @click="handleOpenCreateWorktree"
              >
                + 新建 Worktree
              </button>
            </div>
          </div>
          <button
            v-for="item in localBranchMenuItems"
            :key="item.branch.fullName"
            type="button"
            class="w-full text-left px-3 py-1.5 font-mono-code text-[13px] hover:bg-[var(--gk-hover)] flex items-center justify-between gap-2 cursor-pointer"
            :style="{ color: item.branch.isCurrent ? 'var(--gk-teal)' : 'var(--gk-text)' }"
            :title="
              item.occupiedWt
                ? `分支 ${item.branch.name} 已在 Worktree 打开：${item.occupiedWt.path}（点击跳转）`
                : item.branch.isCurrent
                  ? '当前分支'
                  : `切换到 ${item.branch.name}`
            "
            @click="handleSelectLocalBranch(item.branch.name, item.occupiedWt)"
          >
            <span class="truncate min-w-0">{{ item.branch.isCurrent ? '✓ ' : '' }}{{ item.branch.name }}</span>
            <span class="flex items-center gap-1.5 shrink-0">
              <span
                v-if="item.occupiedWt"
                class="px-1.5 py-0.5 rounded text-[10px] leading-none font-sans font-medium"
                style="background: rgba(63, 182, 198, 0.16); color: var(--gk-teal); border: 1px solid rgba(63, 182, 198, 0.35);"
                :title="`已在 Worktree 打开：${item.occupiedWt.path}`"
              >
                ⎇ 已开
              </span>
              <span v-if="item.branch.ahead || item.branch.behind" class="text-xs" style="color: var(--gk-dim);">
                {{ item.branch.ahead ? `↑${item.branch.ahead}` : '' }} {{ item.branch.behind ? `↓${item.branch.behind}` : '' }}
              </span>
            </span>
          </button>
        </div>
      </div>
    </div>

    <!-- Center: GitKraken Label-OVER-Icon Action Bar (overflow-visible, zero scrollbars) -->
    <div class="flex items-center gap-1.5 shrink-0 overflow-visible">
      <button
        type="button"
        class="flex flex-col items-center justify-center px-3 py-1 rounded-md hover:bg-[var(--gk-hover)] cursor-pointer shrink-0 disabled:opacity-40 disabled:cursor-default"
        :disabled="!tab || ws.busyOp || isNonGit"
        :title="isNonGit ? '当前为普通文件夹模式，初始化 Git 后可用' : '软撤销上次本地提交 (git reset --soft HEAD~1)'"
        @click="emit('requestSoftUndo')"
      >
        <span class="leading-tight font-medium" style="color: var(--gk-muted); font-size: var(--ui-font-sm);">撤销</span>
        <svg class="mt-1" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.65" style="color: var(--gk-text); width: var(--ui-icon); height: var(--ui-icon);">
          <path d="M4.5 6.5H10a3 3 0 1 1 0 6H7.5M4.5 6.5L7 4M4.5 6.5L7 9" />
        </svg>
      </button>

      <!-- Pull Split Button -->
      <div class="relative flex items-stretch shrink-0">
        <button
          type="button"
          class="flex flex-col items-center justify-center pl-3 pr-1.5 py-1 rounded-l-md hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40 disabled:cursor-default"
          :disabled="!tab || ws.busyOp || isNonGit"
          :title="isNonGit ? '当前为普通文件夹模式，初始化 Git 后可用' : `当前默认：${currentPullOption.label} (${currentPullOption.cmd})`"
          @click="handlePrimaryPull"
        >
          <span class="leading-tight font-medium whitespace-nowrap" style="color: var(--gk-muted); font-size: var(--ui-font-sm);">
            {{ currentPullOption.shortLabel }}
          </span>
          <span class="relative inline-flex items-center justify-center mt-1">
            <svg
              viewBox="0 0 16 16"
              fill="none"
              stroke="currentColor"
              stroke-width="1.65"
              :style="{
                color: snap && snap.behind > 0 ? 'var(--gk-amber)' : 'var(--gk-text)',
                width: 'var(--ui-icon)',
                height: 'var(--ui-icon)'
              }"
            >
              <path d="M8 3v8.5M4.8 8.5L8 11.7l3.2-3.2M3.5 13.5h9" />
            </svg>
            <span
              v-if="snap && snap.behind > 0"
              class="absolute -top-1.5 -right-2.5 min-w-[15px] h-[15px] px-1 rounded-full font-mono-code text-[10px] font-bold leading-none flex items-center justify-center"
              style="background: var(--gk-amber); color: #111827; box-shadow: 0 0 0 2px var(--gk-toolbar);"
            >
              {{ snap.behind > 99 ? '99+' : snap.behind }}
            </span>
          </span>
        </button>
        <button
          type="button"
          class="px-1.5 rounded-r-md hover:bg-[var(--gk-hover)] cursor-pointer flex items-center disabled:opacity-40 disabled:cursor-default"
          style="color: var(--gk-muted);"
          :disabled="!tab || ws.busyOp || isNonGit"
          :title="isNonGit ? '当前为普通文件夹模式，初始化 Git 后可用' : '选择拉取策略或设置默认方式'"
          @click.stop="showPullMenu = !showPullMenu; showBranchMenu = false"
        >
          <ChevronIcon :expanded="true" size="sm" />
        </button>

        <div
          v-if="showPullMenu"
          class="absolute left-0 top-full mt-1.5 w-68 rounded-lg border shadow-xl z-40 py-1.5"
          style="background: var(--gk-right); border-color: var(--gk-border);"
          @click.stop
        >
          <div class="px-3 py-1 text-[11px] flex items-center justify-between" style="color: var(--gk-dim);">
            <span>点击名称立即执行</span>
            <span>点击圆点设为默认</span>
          </div>
          <template v-for="opt in pullOptions" :key="opt.id">
            <div
              class="group px-2.5 py-1.5 flex items-center gap-2 hover:bg-[var(--gk-hover)] transition-colors"
            >
              <button
                type="button"
                class="w-4 h-4 rounded-full border flex items-center justify-center shrink-0 cursor-pointer transition-colors"
                :style="
                  ws.defaultPullStrategy === opt.id
                    ? 'border-color: var(--gk-teal); background: rgba(63,182,198,0.2);'
                    : 'border-color: var(--gk-border); background: transparent;'
                "
                :title="`设为默认：${opt.label}`"
                @click.stop="chooseDefaultPull(opt)"
              >
                <span
                  v-if="ws.defaultPullStrategy === opt.id"
                  class="w-2 h-2 rounded-full"
                  style="background: var(--gk-teal);"
                />
              </button>
              <button
                type="button"
                class="flex-1 text-left text-[13px] truncate cursor-pointer"
                :style="{ color: ws.defaultPullStrategy === opt.id ? 'var(--gk-text)' : 'var(--gk-muted)' }"
                :title="`立即执行 ${opt.cmd}`"
                @click="executePullStrategy(opt.id)"
              >
                {{ opt.label }}
              </button>
              <button
                type="button"
                class="shrink-0 text-[11px] px-1.5 py-0.5 rounded cursor-pointer transition-opacity"
                :class="ws.defaultPullStrategy === opt.id ? 'opacity-100' : 'opacity-0 group-hover:opacity-100'"
                :style="
                  ws.defaultPullStrategy === opt.id
                    ? 'background: rgba(63,182,198,0.16); color: var(--gk-teal);'
                    : 'color: var(--gk-dim);'
                "
                @click.stop="chooseDefaultPull(opt)"
              >
                {{ ws.defaultPullStrategy === opt.id ? '默认' : '设为默认' }}
              </button>
            </div>
            <div v-if="opt.dividerAfter" class="my-1 border-t" style="border-color: var(--gk-divider);" />
          </template>
        </div>
      </div>

      <button
        type="button"
        class="flex flex-col items-center justify-center px-3 py-1 rounded-md hover:bg-[var(--gk-hover)] cursor-pointer shrink-0 disabled:opacity-40 disabled:cursor-default"
        :disabled="!tab || ws.busyOp || isNonGit"
        :title="
          isNonGit
            ? '当前为普通文件夹模式，初始化 Git 后可用'
            : snap && snap.ahead > 0
              ? `有 ${snap.ahead} 条本地提交待推送（点击预览并推送）`
              : '预览提交并推送到远端（新分支自动关联上游）'
        "
        @click="emit('requestPush')"
      >
        <span class="leading-tight font-medium" style="color: var(--gk-muted); font-size: var(--ui-font-sm);">推送</span>
        <span class="relative inline-flex items-center justify-center mt-1">
          <svg
            viewBox="0 0 16 16"
            fill="none"
            stroke="currentColor"
            stroke-width="1.65"
            :style="{
              color: snap && snap.ahead > 0 ? 'var(--gk-teal)' : 'var(--gk-text)',
              width: 'var(--ui-icon)',
              height: 'var(--ui-icon)'
            }"
          >
            <path d="M8 12.5V4M4.8 7L8 3.8 11.2 7M3.5 13.5h9" />
          </svg>
          <span
            v-if="snap && snap.ahead > 0"
            class="absolute -top-1.5 -right-2.5 min-w-[15px] h-[15px] px-1 rounded-full font-mono-code text-[10px] font-bold leading-none flex items-center justify-center"
            style="background: var(--gk-teal); color: #0f172a; box-shadow: 0 0 0 2px var(--gk-toolbar);"
          >
            {{ snap.ahead > 99 ? '99+' : snap.ahead }}
          </span>
        </span>
      </button>

      <button
        type="button"
        class="flex flex-col items-center justify-center px-3 py-1 rounded-md hover:bg-[var(--gk-hover)] cursor-pointer shrink-0 disabled:opacity-40 disabled:cursor-default"
        :disabled="!tab || ws.busyOp || isNonGit"
        :title="isNonGit ? '当前为普通文件夹模式，初始化 Git 后可用' : '从当前提交新建分支'"
        @click="emit('openCreateBranch')"
      >
        <span class="leading-tight font-medium" style="color: var(--gk-muted); font-size: var(--ui-font-sm);">分支</span>
        <svg class="mt-1" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.65" style="color: var(--gk-text); width: var(--ui-icon); height: var(--ui-icon);">
          <circle cx="5" cy="4" r="1.5" /><circle cx="5" cy="12" r="1.5" /><circle cx="11.5" cy="6.5" r="1.5" />
          <path d="M5 5.5v5M11.5 8c0 2-1.5 2.5-6.5 2.5" />
        </svg>
      </button>

      <button
        type="button"
        class="flex flex-col items-center justify-center px-3 py-1 rounded-md hover:bg-[var(--gk-hover)] cursor-pointer shrink-0 disabled:opacity-40 disabled:cursor-default"
        :disabled="!tab || ws.busyOp || isNonGit"
        :title="isNonGit ? '当前为普通文件夹模式，初始化 Git 后可用' : '储藏当前工作区改动 (git stash push)'"
        @click="handleStash"
      >
        <span class="leading-tight font-medium" style="color: var(--gk-muted); font-size: var(--ui-font-sm);">储藏</span>
        <svg class="mt-1" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.65" style="color: var(--gk-text); width: var(--ui-icon); height: var(--ui-icon);">
          <path d="M3 8.5v4a1 1 0 0 0 1 1h8a1 1 0 0 0 1-1v-4M8 3v6.5M5.5 7L8 9.5 10.5 7" />
        </svg>
      </button>

      <button
        type="button"
        class="flex flex-col items-center justify-center px-3 py-1 rounded-md hover:bg-[var(--gk-hover)] cursor-pointer shrink-0 disabled:opacity-40 disabled:cursor-default"
        :disabled="!tab || ws.busyOp || isNonGit || !snap?.stashes.length"
        :title="isNonGit ? '当前为普通文件夹模式，初始化 Git 后可用' : '弹出最近一次储藏 (git stash pop)'"
        @click="handlePop"
      >
        <span class="leading-tight font-medium" style="color: var(--gk-muted); font-size: var(--ui-font-sm);">弹出</span>
        <svg class="mt-1" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.65" style="color: var(--gk-text); width: var(--ui-icon); height: var(--ui-icon);">
          <path d="M3 8.5v4a1 1 0 0 0 1 1h8a1 1 0 0 0 1-1v-4M8 9.5V3M5.5 5.5L8 3l2.5 2.5" />
        </svg>
      </button>

      <div class="w-px h-8 mx-1.5" style="background: var(--gk-border);" />

      <!-- Full-Screen View Switchers: Git | Code | Terminal -->
      <button
        type="button"
        class="flex flex-col items-center justify-center px-3.5 py-1 rounded-md hover:bg-[var(--gk-hover)] cursor-pointer shrink-0"
        :style="{ background: activeView === 'git' ? 'rgba(63,182,198,0.18)' : '' }"
        title="Git 提交图谱与变更管理视图"
        @click="ws.setActiveView('git')"
      >
        <span class="leading-tight font-medium" :style="{ color: activeView === 'git' ? 'var(--gk-teal)' : 'var(--gk-muted)', fontSize: 'var(--ui-font-sm)' }">Git</span>
        <svg class="mt-1" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.65" :style="{ color: activeView === 'git' ? 'var(--gk-teal)' : 'var(--gk-text)', width: 'var(--ui-icon)', height: 'var(--ui-icon)' }">
          <circle cx="8" cy="4" r="2" /><circle cx="8" cy="12" r="2" /><path d="M8 6v4" />
        </svg>
      </button>

      <button
        type="button"
        class="flex flex-col items-center justify-center px-3.5 py-1 rounded-md hover:bg-[var(--gk-hover)] cursor-pointer shrink-0"
        :style="{ background: activeView === 'code' ? 'rgba(76,139,245,0.22)' : '' }"
        title="工程文件浏览与多标签编辑（再次点击返回 Git）"
        @click="toggleCodeView"
      >
        <span class="leading-tight font-medium flex items-center gap-1" :style="{ color: activeView === 'code' ? 'var(--gk-blue)' : 'var(--gk-muted)', fontSize: 'var(--ui-font-sm)' }">
          <span>代码</span>
          <span
            v-if="tab && Object.keys(tab.dirtyFiles).length > 0"
            class="w-1.5 h-1.5 rounded-full"
            style="background: var(--gk-amber);"
          />
        </span>
        <span class="font-mono-code font-bold mt-1 flex items-center justify-center leading-none" :style="{ color: activeView === 'code' ? 'var(--gk-blue)' : 'var(--gk-text)', height: 'var(--ui-icon)', fontSize: 'calc(var(--ui-icon) - 2px)' }">&lt;/&gt;</span>
      </button>

      <button
        type="button"
        class="flex flex-col items-center justify-center px-3.5 py-1 rounded-md hover:bg-[var(--gk-hover)] cursor-pointer shrink-0"
        :style="{ background: activeView === 'terminal' ? 'rgba(63,182,198,0.22)' : '' }"
        title="整屏打开/切回本机真实终端 (Ctrl+`)"
        @click="ws.toggleTerminalView()"
      >
        <span class="leading-tight font-medium" :style="{ color: activeView === 'terminal' ? 'var(--gk-teal)' : 'var(--gk-muted)', fontSize: 'var(--ui-font-sm)' }">终端</span>
        <span class="font-mono-code font-bold mt-1 flex items-center justify-center leading-none" :style="{ color: activeView === 'terminal' ? 'var(--gk-teal)' : 'var(--gk-text)', height: 'var(--ui-icon)', fontSize: 'calc(var(--ui-icon) - 2px)' }">&gt;_</span>
      </button>

      <button
        type="button"
        class="flex flex-col items-center justify-center px-3.5 py-1 rounded-md hover:bg-[var(--gk-hover)] cursor-pointer shrink-0 disabled:opacity-40"
        :style="{ background: props.aiOpen ? 'rgba(177, 92, 230, 0.22)' : '' }"
        :disabled="!tab"
        title="展开/收起右侧 AI 助手抽屉（Git 操作助手与代码审查）"
        @click="emit('openAiAssistant')"
      >
        <span class="leading-tight font-medium" style="color: #d6a8ff; font-size: var(--ui-font-sm);">AI 助手</span>
        <svg class="mt-1" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" style="color: #d6a8ff; width: var(--ui-icon); height: var(--ui-icon);">
          <path d="M12 3l1.9 5.1L19 10l-5.1 1.9L12 17l-1.9-5.1L5 10l5.1-1.9L12 3z" />
          <path d="M19 15l.9 2.1L22 18l-2.1.9L19 21l-.9-2.1L16 18l2.1-.9L19 15z" />
        </svg>
      </button>

      <button
        type="button"
        class="relative flex flex-col items-center justify-center px-3.5 py-1 rounded-md hover:bg-[var(--gk-hover)] cursor-pointer shrink-0"
        :style="{ background: activeView === 'tools' ? 'rgba(63,182,198,0.22)' : '' }"
        title="实用工具箱（JSON 转换、抓包调试等，整屏内容区展示）"
        @click="ws.toggleToolsView()"
      >
        <span
          v-if="proxy.status.running || proxy.pendingBreakpointCount > 0"
          class="absolute top-0.5 right-0.5 flex items-center gap-0.5 pointer-events-none"
        >
          <span
            v-if="proxy.status.running"
            class="w-2 h-2 rounded-full animate-pulse"
            style="background: #22c55e; box-shadow: 0 0 6px rgba(34, 197, 94, 0.75);"
            title="抓包代理运行中"
          />
          <span
            v-if="proxy.pendingBreakpointCount > 0"
            class="min-w-[16px] h-4 px-1 rounded-full text-[10px] leading-4 font-bold text-center animate-pulse"
            style="background: #ef4444; color: #fff;"
            title="待处理抓包断点数量"
          >
            {{ proxy.pendingBreakpointCount > 99 ? '99+' : proxy.pendingBreakpointCount }}
          </span>
        </span>
        <span
          class="leading-tight font-medium"
          :style="{ color: activeView === 'tools' ? 'var(--gk-teal)' : 'var(--gk-muted)', fontSize: 'var(--ui-font-sm)' }"
        >
          工具
        </span>
        <svg
          class="mt-1"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="1.9"
          stroke-linecap="round"
          stroke-linejoin="round"
          :style="{ color: activeView === 'tools' ? 'var(--gk-teal)' : 'var(--gk-text)', width: 'var(--ui-icon)', height: 'var(--ui-icon)' }"
        >
          <path d="M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94l-3.76 3.76z" />
        </svg>
      </button>

      <button
        v-if="(snap && snap.state.mode !== 'normal') || activeView === 'conflict'"
        type="button"
        class="flex flex-col items-center justify-center px-3.5 py-1 rounded-md cursor-pointer shrink-0 border"
        :style="{
          background: activeView === 'conflict' ? 'rgba(229,83,75,0.28)' : 'rgba(229,83,75,0.14)',
          borderColor: 'rgba(229,83,75,0.65)'
        }"
        title="打开三栏可视化冲突解决器"
        @click="ws.openConflictResolver()"
      >
        <span class="leading-tight font-semibold flex items-center gap-1" style="color: #ff9b95; font-size: var(--ui-font-sm);">
          <span>解决冲突</span>
          <span
            v-if="snap && snap.state.conflictFiles.length > 0"
            class="font-mono-code px-1.5 rounded"
            style="background: rgba(229,83,75,0.35); color: #fff; font-size: var(--ui-font-xs);"
          >
            {{ snap.state.conflictFiles.length }}
          </span>
        </span>
        <span class="font-mono-code font-bold mt-1 flex items-center justify-center leading-none" style="color: #ff9b95; height: var(--ui-icon); font-size: calc(var(--ui-icon) - 1px);">⚡</span>
      </button>
    </div>

    <!-- Right: Git Log + Refresh + Right Panel Toggle + Search -->
    <div class="flex items-center gap-1.5 shrink-0 flex-1 justify-end">
      <button
        type="button"
        class="px-2 py-1.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer inline-flex items-center gap-1 text-xs font-medium"
        :style="{
          background: ws.gitLogOpen ? 'rgba(63,182,198,0.18)' : '',
          color: ws.gitLogOpen ? 'var(--gk-teal)' : 'var(--gk-muted)'
        }"
        title="展开/收起 Git 命令执行日志"
        @click="ws.toggleGitLog()"
      >
        <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" class="w-3.5 h-3.5">
          <rect x="2" y="2.5" width="12" height="11" rx="1.5" />
          <path d="M4.5 6l2 2-2 2M8 10h3.5" />
        </svg>
        <span class="hidden lg:inline">Git 日志</span>
      </button>
      <button
        type="button"
        class="p-2 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
        style="color: var(--gk-muted);"
        title="刷新当前仓库状态"
        @click="ws.refreshRepo(ws.activeRepoPath, false, { syncFiles: true })"
      >
        <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.65" style="width: var(--ui-icon); height: var(--ui-icon);">
          <path d="M13 8a5 5 0 1 1-1.3-3.4M13 2.8v2.7h-2.7" />
        </svg>
      </button>
      <button
        v-if="activeView === 'git' && !isNonGit"
        type="button"
        class="p-2 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
        :style="{ color: ws.rightVisible && !props.aiOpen ? 'var(--gk-teal)' : 'var(--gk-muted)' }"
        title="展开/收起右侧提交面板"
        @click="emit('toggleRightPanel')"
      >
        <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.65" style="width: var(--ui-icon); height: var(--ui-icon);">
          <rect x="2" y="2.5" width="12" height="11" rx="1.5" />
          <path d="M10 2.5v11" />
        </svg>
      </button>
      <button
        type="button"
        class="p-2 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
        style="color: var(--gk-muted);"
        title="快切仓库或分支"
        @click="emit('openPalette')"
      >
        <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.65" style="width: var(--ui-icon); height: var(--ui-icon);">
          <circle cx="7" cy="7" r="4.5" />
          <path d="M10.5 10.5L13.5 13.5" />
        </svg>
      </button>
    </div>
  </header>
</template>
