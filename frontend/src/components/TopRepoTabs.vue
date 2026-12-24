<script setup lang="ts">
import { computed } from 'vue'
import { WindowToggleMaximise } from '../../wailsjs/runtime/runtime'
import { useWorkspaceStore } from '../stores/workspace'
import { useTerminalStore } from '../stores/terminal'
import { isMacPlatform, modKeyLabel } from '../utils/platform'

const props = defineProps<{
  settingsOpen?: boolean
}>()

const emit = defineEmits<{
  (e: 'openPalette'): void
  (e: 'openClone'): void
  (e: 'requestCloseRepo', repoPath: string): void
  (e: 'toggleSettings'): void
  (e: 'closeSettings'): void
}>()

const ws = useWorkspaceStore()
const term = useTerminalStore()

const isMac = computed(() => isMacPlatform(ws.envInfo?.os))
const mod = computed(() => modKeyLabel(ws.envInfo?.os))
const runningTotal = computed(() => term.runningRepos.length)

function repoName(path: string): string {
  const tab = ws.repoTabs[path]
  if (tab?.repoName) return tab.repoName
  const parts = path.replace(/\\/g, '/').split('/').filter(Boolean)
  return parts[parts.length - 1] || path
}

function repoChangeCount(path: string): number {
  return ws.repoTabs[path]?.snapshot?.changes.length || 0
}

function handleTitlebarDblClick(ev: MouseEvent) {
  const el = ev.target as HTMLElement | null
  if (el?.closest('.wails-no-drag, button, input, select, a')) return
  try {
    WindowToggleMaximise()
  } catch {
    // Ignore outside Wails desktop runtime
  }
}
</script>

<template>
  <div
    class="h-11 shrink-0 flex items-end pr-3 gap-1 select-none border-b wails-drag overflow-x-auto"
    :class="isMac ? 'pl-[78px]' : 'pl-3'"
    style="background: var(--gk-tabbar); border-color: var(--gk-border);"
    @dblclick="handleTitlebarDblClick"
  >
    <!-- Open / Import Button -->
    <button
      type="button"
      class="wails-no-drag self-center p-1.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer shrink-0"
      style="color: var(--gk-muted);"
      :title="`打开或切换工程 (${mod}+P)`"
      @click="emit('openPalette')"
    >
      <svg class="w-4 h-4" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6">
        <path d="M2 4.5A1.5 1.5 0 0 1 3.5 3h3l1.3 1.5h4.7A1.5 1.5 0 0 1 14 6v6a1.5 1.5 0 0 1-1.5 1.5h-9A1.5 1.5 0 0 1 2 12V4.5z" />
      </svg>
    </button>

    <!-- Repo Tabs -->
    <div class="flex items-end gap-1 h-full pt-1.5 min-w-0">
      <div
        v-for="path in ws.openRepos"
        :key="path"
        class="wails-no-drag group h-full px-3.5 rounded-t-md flex items-center gap-2 text-[13px] cursor-pointer shrink-0 transition-colors"
        :style="
          path === ws.activeRepoPath
            ? 'background: var(--gk-toolbar); color: var(--gk-text); border: 1px solid var(--gk-border); border-bottom-color: var(--gk-toolbar); font-weight: 600;'
            : 'background: transparent; color: var(--gk-muted); border: 1px solid transparent;'
        "
        :title="ws.repoTabs[path]?.snapshot?.notGitRepo ? `${path}（普通文件夹 · 未初始化 Git）` : path"
        @click="ws.switchRepo(path); emit('closeSettings')"
      >
        <span
          class="w-2 h-2 rounded-full shrink-0"
          :class="term.hasRunningInRepo(path) ? 'animate-pulse' : ''"
          :style="{ background: term.hasRunningInRepo(path) ? 'var(--gk-green)' : 'var(--gk-dim)' }"
          :title="term.hasRunningInRepo(path) ? '该工程终端有后台运行进程' : '终端空闲'"
        />
        <span class="truncate max-w-[160px]">{{ repoName(path) }}</span>
        <span
          v-if="ws.hasDirtyInRepo(path)"
          class="w-2 h-2 rounded-full shrink-0"
          style="background: var(--gk-amber);"
          title="存在未保存的代码修改"
        />
        <span
          v-else-if="repoChangeCount(path) > 0"
          class="font-mono-code text-xs shrink-0"
          style="color: var(--gk-amber);"
          :title="`${repoChangeCount(path)} 处工作区变更`"
        >
          •{{ repoChangeCount(path) }}
        </span>
        <button
          type="button"
          class="ml-0.5 px-1 rounded opacity-60 hover:opacity-100 hover:bg-[var(--gk-hover)] cursor-pointer text-sm leading-none"
          title="关闭该工程标签"
          @click.stop="emit('requestCloseRepo', path)"
        >
          ×
        </button>
      </div>
    </div>

    <!-- Add New Tab -->
    <button
      type="button"
      class="wails-no-drag self-center ml-0.5 p-1.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer shrink-0"
      style="color: var(--gk-muted);"
      :title="`添加或导入本地仓库/文件夹 (${mod}+P)`"
      @click="emit('openPalette')"
    >
      <svg class="w-4 h-4" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6">
        <path d="M8 3.5v9M3.5 8h9" />
      </svg>
    </button>

    <!-- Clone Git URL -->
    <button
      type="button"
      class="wails-no-drag self-center p-1.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer shrink-0 transition-colors"
      style="color: var(--gk-teal);"
      title="导入 Git 链接并自动克隆仓库"
      aria-label="导入 Git 链接"
      @click="emit('openClone')"
    >
      <svg class="w-4 h-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round">
        <path d="M12 13v8" />
        <path d="m9 18 3 3 3-3" />
        <path d="M4 14.9A7 7 0 1 1 15.71 8h1.79a4.5 4.5 0 0 1 2.5 8.24" />
      </svg>
    </button>

    <div class="flex-1 min-w-[24px] h-full" />

    <!-- Right Utilities -->
    <div class="wails-no-drag flex items-center gap-2 self-center shrink-0">
      <span
        v-if="runningTotal > 0"
        class="hidden md:inline-flex items-center gap-1.5 px-2.5 py-0.5 rounded text-xs"
        style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
      >
        <span class="w-2 h-2 rounded-full animate-pulse" style="background: var(--gk-green);" />
        <span>{{ runningTotal }} 终端保活中</span>
      </span>

      <button
        type="button"
        class="w-7 h-7 rounded-md hover:bg-[var(--gk-hover)] cursor-pointer flex items-center justify-center transition-colors"
        :style="{
          border: `1px solid ${props.settingsOpen ? 'var(--gk-blue)' : 'transparent'}`,
          color: props.settingsOpen ? '#8ab4ff' : 'var(--gk-muted)',
          background: props.settingsOpen ? 'rgba(76, 139, 245, 0.18)' : 'transparent'
        }"
        title="应用设置（主题、字体与 AI 模型配置）"
        aria-label="应用设置"
        @click="emit('toggleSettings')"
      >
        <svg class="w-4 h-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9">
          <circle cx="12" cy="12" r="3" />
          <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
        </svg>
      </button>
    </div>
  </div>
</template>
