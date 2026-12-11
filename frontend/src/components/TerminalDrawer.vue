<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import * as api from '../api/wails'
import { useWorkspaceStore } from '../stores/workspace'
import { useTerminalStore } from '../stores/terminal'
import TerminalPane from './TerminalPane.vue'
import ChevronIcon from './ChevronIcon.vue'

const ws = useWorkspaceStore()
const term = useTerminalStore()

const showShellMenu = ref(false)
const paneRefs = new Map<string, InstanceType<typeof TerminalPane>>()

const activeRepo = computed(() => ws.activeRepoPath)
const isTerminalView = computed(() => ws.activeTab?.activeView === 'terminal')
const repoSessions = computed(() => (activeRepo.value ? term.sessionsForRepo(activeRepo.value) : []))
const activeSid = computed(() => (activeRepo.value ? term.activeSessionIdForRepo(activeRepo.value) : ''))
const shells = computed(() => ws.envInfo?.shells || [])

function setPaneRef(sessionId: string, el: unknown) {
  if (el) {
    paneRefs.set(sessionId, el as InstanceType<typeof TerminalPane>)
  } else {
    paneRefs.delete(sessionId)
  }
}

watch(
  () => [ws.activeRepoPath, isTerminalView.value],
  ([repoPath, visible]) => {
    if (visible && typeof repoPath === 'string' && repoPath) {
      void term.ensureRepoTerminal(repoPath)
    }
  },
  { immediate: true }
)

function closeMenus() {
  showShellMenu.value = false
}

onMounted(() => window.addEventListener('click', closeMenus))
onBeforeUnmount(() => window.removeEventListener('click', closeMenus))

function clearActivePane() {
  if (!activeSid.value) return
  paneRefs.get(activeSid.value)?.clearBuffer()
}

async function openExternal() {
  if (!activeRepo.value) return
  try {
    await api.openExternalTerminal(activeRepo.value)
  } catch (err) {
    ws.showNotice({ type: 'error', message: err instanceof Error ? err.message : String(err) })
  }
}
</script>

<template>
  <section
    v-show="isTerminalView && activeRepo"
    class="flex-1 flex flex-col min-w-0 min-h-0 select-none"
    style="background: var(--gk-term);"
  >
    <!-- Terminal Tab Header -->
    <div
      class="h-10 px-3 flex items-center justify-between gap-2 border-b shrink-0 overflow-visible"
      style="background: var(--gk-left); border-color: var(--gk-border);"
    >
      <div class="flex items-center gap-1.5 min-w-0">
        <span class="text-xs font-medium mr-1 shrink-0" style="color: var(--gk-muted);">
          本机终端 · {{ ws.activeTab?.repoName }}
        </span>

        <div
          v-for="s in repoSessions"
          :key="s.sessionId"
          class="inline-flex items-center gap-2 px-3 py-1 rounded-md font-mono-code text-[13px] cursor-pointer shrink-0"
          :style="
            s.sessionId === activeSid
              ? 'background: var(--gk-toolbar); color: var(--gk-text); border: 1px solid var(--gk-border);'
              : 'color: var(--gk-muted); border: 1px solid transparent;'
          "
          @click="term.selectSession(activeRepo, s.sessionId)"
        >
          <span
            class="w-2 h-2 rounded-full"
            :style="{ background: s.exited ? 'var(--gk-red)' : 'var(--gk-green)' }"
          />
          <span>&gt;_ {{ s.title }}</span>
          <button
            type="button"
            class="ml-0.5 opacity-60 hover:opacity-100 cursor-pointer"
            title="关闭此终端"
            @click.stop="term.closeSession(s.sessionId)"
          >
            ×
          </button>
        </div>

        <!-- Add Terminal + Shell Picker -->
        <div class="relative flex items-center shrink-0">
          <button
            type="button"
            class="px-2 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer text-sm"
            style="color: var(--gk-muted);"
            title="在当前工程新建终端"
            @click="term.createSession(activeRepo, shells[0]?.id || '')"
          >
            +
          </button>
          <button
            v-if="shells.length > 1"
            type="button"
            class="px-1.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer flex items-center"
            style="color: var(--gk-muted);"
            title="选择终端 Shell 类型"
            @click.stop="showShellMenu = !showShellMenu"
          >
            <ChevronIcon :expanded="true" size="sm" />
          </button>
          <div
            v-if="showShellMenu"
            class="absolute left-0 top-full mt-1 w-44 rounded-lg border shadow-xl z-40 py-1"
            style="background: var(--gk-right); border-color: var(--gk-border);"
            @click.stop
          >
            <button
              v-for="sh in shells"
              :key="sh.id"
              type="button"
              class="w-full text-left px-3 py-2 text-[13px] hover:bg-[var(--gk-hover)] cursor-pointer font-mono-code"
              style="color: var(--gk-text);"
              @click="showShellMenu = false; term.createSession(activeRepo, sh.id)"
            >
              &gt;_ {{ sh.name }}
            </button>
          </div>
        </div>
      </div>

      <!-- Right Controls -->
      <div class="flex items-center gap-2 shrink-0 text-[13px]" style="color: var(--gk-muted);">
        <button
          type="button"
          class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
          title="用系统外部终端打开此工程目录"
          @click="openExternal"
        >
          外部终端打开
        </button>
        <button
          type="button"
          class="px-2 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
          title="清空终端输出"
          @click="clearActivePane"
        >
          清屏
        </button>
        <button
          type="button"
          class="px-2.5 py-1 rounded font-medium cursor-pointer"
          style="border: 1px solid var(--gk-border); color: var(--gk-text); background: var(--gk-toolbar);"
          @click="ws.toggleTerminalView()"
        >
          返回 {{ ws.activeTab?.lastNonTerminalView === 'code' ? '代码' : 'Git' }}
        </button>
      </div>
    </div>

    <!-- Keep-Alive Multi-Repo Full-Screen Terminal Canvas -->
    <div class="flex-1 min-h-0 relative overflow-hidden">
      <div
        v-for="s in term.sessions"
        :key="s.sessionId"
        v-show="isTerminalView && s.repoPath === activeRepo && s.sessionId === activeSid"
        class="absolute inset-0"
      >
        <TerminalPane
          :ref="(el) => setPaneRef(s.sessionId, el)"
          :session-id="s.sessionId"
          :visible="Boolean(isTerminalView && s.repoPath === activeRepo && s.sessionId === activeSid)"
        />
      </div>
    </div>
  </section>
</template>
