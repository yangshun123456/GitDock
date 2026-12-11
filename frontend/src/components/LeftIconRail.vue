<script setup lang="ts">
import { computed } from 'vue'
import { useWorkspaceStore } from '../stores/workspace'
import CloudIcon from './CloudIcon.vue'

const ws = useWorkspaceStore()
const snap = computed(() => ws.activeSnapshot)
const tab = computed(() => ws.activeTab)

function switchView(mode: 'git' | 'files') {
  if (mode === 'git') {
    ws.setActiveView('git')
    if (tab.value?.openedFile) {
      ws.closeOpenedFile()
    }
  } else {
    ws.setActiveView('code')
  }
}
</script>

<template>
  <aside
    class="w-11 shrink-0 flex flex-col items-center py-2.5 gap-3.5 border-r select-none"
    style="background: var(--gk-left); border-color: var(--gk-border); color: var(--gk-muted);"
  >
    <button
      type="button"
      class="w-6 h-6 rounded-full flex items-center justify-center hover:bg-[var(--gk-hover)] cursor-pointer text-sm"
      style="border: 1px solid var(--gk-border); color: var(--gk-text);"
      title="展开左侧面板"
      @click="ws.leftCollapsed = false"
    >
      ›
    </button>

    <button
      type="button"
      class="flex flex-col items-center gap-0.5 px-1 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
      title="本地分支与提交图谱"
      @click="switchView('git')"
    >
      <span class="text-sm">⎇</span>
      <span class="font-mono-code text-xs">{{ snap?.localBranches.length ?? 0 }}</span>
    </button>

    <button
      type="button"
      class="flex flex-col items-center gap-0.5 px-1 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
      title="远端分支"
      @click="switchView('git')"
    >
      <CloudIcon size="md" style="color: var(--gk-blue);" />
      <span class="font-mono-code text-xs">{{ snap?.remoteBranches.length ?? 0 }}</span>
    </button>

    <button
      type="button"
      class="flex flex-col items-center gap-0.5 px-1 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
      title="浏览与编辑工程文件"
      @click="switchView('files')"
    >
      <span class="text-sm">📄</span>
      <span class="font-mono-code text-xs">源码</span>
    </button>
  </aside>
</template>
