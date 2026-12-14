import { defineStore } from 'pinia'
import * as api from '../api/wails'
import type { SessionInfo, TerminalExitEvent, TerminalOutputEvent } from '../api/wails'
import { useWorkspaceStore } from './workspace'

export interface TerminalTabSession extends SessionInfo {
  exited: boolean
  exitCode?: number
}

export const useTerminalStore = defineStore('terminal', {
  state: () => ({
    sessions: [] as TerminalTabSession[],
    activeByRepo: {} as Record<string, string>,
    runningRepos: [] as string[],
    listenersInitialized: false,
    outputListeners: {} as Record<string, Array<(data: string) => void>>,
    bufferedOutputs: {} as Record<string, string[]>
  }),

  getters: {
    sessionsForRepo: (state) => (repoPath: string): TerminalTabSession[] =>
      state.sessions.filter((s) => s.repoPath === repoPath),

    activeSessionIdForRepo: (state) => (repoPath: string): string => {
      const current = state.activeByRepo[repoPath]
      if (current && state.sessions.some((s) => s.sessionId === current && s.repoPath === repoPath)) {
        return current
      }
      return state.sessions.find((s) => s.repoPath === repoPath)?.sessionId || ''
    },

    hasRunningInRepo: (state) => (repoPath: string): boolean =>
      state.runningRepos.includes(repoPath)
  },

  actions: {
    initListeners() {
      if (this.listenersInitialized) return
      this.listenersInitialized = true

      api.onTerminalOutput((ev: TerminalOutputEvent) => {
        const handlers = this.outputListeners[ev.sessionId]
        if (handlers && handlers.length > 0) {
          handlers.forEach((fn) => fn(ev.data))
        } else {
          if (!this.bufferedOutputs[ev.sessionId]) this.bufferedOutputs[ev.sessionId] = []
          this.bufferedOutputs[ev.sessionId].push(ev.data)
        }
      })

      api.onTerminalExit((ev: TerminalExitEvent) => {
        const s = this.sessions.find((x) => x.sessionId === ev.sessionId)
        if (s) {
          s.exited = true
          s.exitCode = ev.exitCode
          s.running = false
        }
        const exitMsg = `\r\n\x1b[90m[进程已退出，退出码 ${ev.exitCode}]\x1b[0m\r\n`
        const handlers = this.outputListeners[ev.sessionId]
        if (handlers && handlers.length > 0) {
          handlers.forEach((fn) => fn(exitMsg))
        }
      })

      setInterval(() => {
        void this.pollRunningRepos()
      }, 2500)
    },

    registerOutputHandler(sessionId: string, fn: (data: string) => void): () => void {
      if (!this.outputListeners[sessionId]) {
        this.outputListeners[sessionId] = []
      }
      this.outputListeners[sessionId].push(fn)
      const pending = this.bufferedOutputs[sessionId]
      if (pending && pending.length > 0) {
        pending.forEach((chunk) => fn(chunk))
        delete this.bufferedOutputs[sessionId]
      }
      return () => {
        const list = this.outputListeners[sessionId]
        if (!list) return
        const idx = list.indexOf(fn)
        if (idx >= 0) list.splice(idx, 1)
      }
    },

    async pollRunningRepos() {
      try {
        this.runningRepos = await api.listRunningRepos()
      } catch {
        // Ignore polling errors outside Wails runtime
      }
    },

    async ensureRepoTerminal(repoPath: string, shellId = '') {
      if (!repoPath) return
      const existing = this.sessions.filter((s) => s.repoPath === repoPath && !s.exited)
      if (existing.length > 0) {
        if (!this.activeByRepo[repoPath]) {
          this.activeByRepo[repoPath] = existing[0].sessionId
        }
        return
      }
      await this.createSession(repoPath, shellId)
    },

    async createSession(repoPath: string, shellId = '', cols = 100, rows = 28) {
      const info = await api.createTerminal(repoPath, shellId, cols, rows)
      this.sessions.push({ ...info, exited: false })
      this.activeByRepo[repoPath] = info.sessionId
      return info
    },

    selectSession(repoPath: string, sessionId: string) {
      this.activeByRepo[repoPath] = sessionId
    },

    async writeInput(sessionId: string, data: string) {
      await api.writeTerminal(sessionId, data)
    },

    async resizeSession(sessionId: string, cols: number, rows: number) {
      await api.resizeTerminal(sessionId, cols, rows)
    },

    async closeSession(sessionId: string) {
      const idx = this.sessions.findIndex((s) => s.sessionId === sessionId)
      if (idx < 0) return
      const repoPath = this.sessions[idx].repoPath
      await api.closeTerminal(sessionId).catch(() => {})
      this.sessions.splice(idx, 1)
      delete this.outputListeners[sessionId]
      delete this.bufferedOutputs[sessionId]
      if (this.activeByRepo[repoPath] === sessionId) {
        const next = this.sessions.find((s) => s.repoPath === repoPath)
        this.activeByRepo[repoPath] = next?.sessionId || ''
      }
    },

    async closeRepoSessions(repoPath: string) {
      const removed = this.sessions.filter((s) => s.repoPath === repoPath)
      await api.closeRepoTerminals(repoPath).catch(() => {})
      this.sessions = this.sessions.filter((s) => s.repoPath !== repoPath)
      for (const s of removed) {
        delete this.outputListeners[s.sessionId]
        delete this.bufferedOutputs[s.sessionId]
      }
      delete this.activeByRepo[repoPath]
    },

    async runCommandInRepo(repoPath: string, command: string) {
      const ws = useWorkspaceStore()
      ws.setActiveView('terminal')
      await this.ensureRepoTerminal(repoPath)
      const sid = this.activeSessionIdForRepo(repoPath)
      if (sid) {
        await this.writeInput(sid, command.endsWith('\n') ? command : `${command}\n`)
      }
    },

    async runScriptInDir(repoPath: string, workDir: string, title: string, command: string) {
      if (!repoPath || !command) return
      const ws = useWorkspaceStore()
      ws.setActiveView('terminal')
      const info = await api.createTerminalInDir(repoPath, workDir, title, '', 100, 28)
      this.sessions.push({ ...info, exited: false })
      this.activeByRepo[repoPath] = info.sessionId
      await this.writeInput(info.sessionId, command.endsWith('\n') ? command : `${command}\n`)
    }
  }
})
