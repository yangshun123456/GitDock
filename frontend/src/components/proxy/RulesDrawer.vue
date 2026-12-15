<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import * as api from '../../api/wails'
import type {
  ProxyBodyMod,
  ProxyHeaderMod,
  ProxyKeyValue,
  ProxyMatchType,
  ProxyRule,
  ProxyRuleGroup,
  ProxyRuleType
} from '../../api/wails'
import { useProxyStore } from '../../stores/proxy'
import UiCheckbox from '../UiCheckbox.vue'
import type { ProxyRuleDraftSeed } from './PacketCaptureTool.vue'

const props = defineProps<{
  open: boolean
  draftSeed: ProxyRuleDraftSeed | null
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'toast', payload: { type: 'success' | 'info' | 'warning' | 'error'; message: string }): void
}>()

const proxy = useProxyStore()

const PIPELINE_STAGES = [
  '1. Map Remote',
  '2. 请求断点',
  '3. Map Local / Mock',
  '4. Rewrite',
  '5. 响应断点',
  '6. 弱网限速'
]

const RULE_TYPE_OPTIONS: Array<{ id: ProxyRuleType; label: string; badge: string; color: string }> = [
  { id: 'map_remote', label: 'Map Remote（远程重定向）', badge: 'Remote', color: 'var(--gk-blue)' },
  { id: 'map_local', label: 'Map Local（本地文件/目录）', badge: 'Local', color: 'var(--gk-teal)' },
  { id: 'mock', label: 'Mock（直接返回响应）', badge: 'Mock', color: 'var(--gk-green)' },
  { id: 'rewrite_request', label: 'Rewrite Request（改写请求）', badge: 'Req改写', color: 'var(--gk-purple)' },
  { id: 'rewrite_response', label: 'Rewrite Response（改写响应）', badge: 'Res改写', color: 'var(--gk-purple)' },
  { id: 'breakpoint_request', label: '请求断点（拦截请求）', badge: 'Req断点', color: 'var(--gk-amber)' },
  { id: 'breakpoint_response', label: '响应断点（拦截响应）', badge: 'Res断点', color: 'var(--gk-amber)' }
]

const MATCH_TYPE_OPTIONS: Array<{ id: ProxyMatchType; label: string }> = [
  { id: 'wildcard', label: '通配符 (* / ?)' },
  { id: 'contains', label: '包含子串' },
  { id: 'regex', label: '正则表达式' }
]

const HTTP_METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'OPTIONS', 'HEAD']

const HEADER_OP_OPTIONS: Array<{ id: 'set' | 'add' | 'remove'; label: string }> = [
  { id: 'set', label: '覆盖 (set)' },
  { id: 'add', label: '追加 (add)' },
  { id: 'remove', label: '删除 (remove)' }
]

const BODY_MOD_OPTIONS: Array<{ id: ProxyBodyMod['mode']; label: string }> = [
  { id: 'none', label: '不修改 Body' },
  { id: 'replace_all', label: '整体替换' },
  { id: 'string_replace', label: '文本查找替换' },
  { id: 'regex_replace', label: '正则替换' }
]

const localGroups = ref<ProxyRuleGroup[]>([])
const selectedGroupId = ref('')
const selectedRuleId = ref('')
const dirty = ref(false)
const saving = ref(false)
const newGroupName = ref('')
const addingGroup = ref(false)
const renamingGroupId = ref('')
const renameGroupInput = ref('')

function makeId(prefix: string): string {
  return `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 7)}`
}

function defaultBodyMod(): ProxyBodyMod {
  return { mode: 'none', find: '', replace: '', content: '' }
}

function normalizeRule(raw: Partial<ProxyRule>): ProxyRule {
  return {
    id: raw.id || makeId('rule'),
    name: raw.name ?? '未命名规则',
    enabled: raw.enabled ?? true,
    type: (raw.type as ProxyRuleType) || 'mock',
    methods: Array.isArray(raw.methods) ? [...raw.methods] : [],
    matchType: (raw.matchType as ProxyMatchType) || 'wildcard',
    pattern: raw.pattern ?? '',
    targetUrl: raw.targetUrl ?? '',
    preservePath: raw.preservePath ?? true,
    localPath: raw.localPath ?? '',
    isDir: raw.isDir ?? false,
    mockStatus: raw.mockStatus && raw.mockStatus >= 100 ? raw.mockStatus : 200,
    mockHeaders: Array.isArray(raw.mockHeaders) ? raw.mockHeaders.map((h) => ({ ...h })) : [],
    mockBody: raw.mockBody ?? '',
    rewriteStatus: raw.rewriteStatus ?? 0,
    headerMods: Array.isArray(raw.headerMods) ? raw.headerMods.map((m) => ({ ...m })) : [],
    queryMods: Array.isArray(raw.queryMods) ? raw.queryMods.map((m) => ({ ...m })) : [],
    bodyMod: raw.bodyMod ? { ...raw.bodyMod } : defaultBodyMod()
  }
}

function cloneGroups(groups: ProxyRuleGroup[]): ProxyRuleGroup[] {
  return (groups || []).map((g) => ({
    id: g.id || makeId('grp'),
    name: g.name || '未命名分组',
    enabled: Boolean(g.enabled),
    rules: (g.rules || []).map((r) => normalizeRule(r))
  }))
}

function ruleTypeMeta(type: string) {
  return (
    RULE_TYPE_OPTIONS.find((item) => item.id === type) || {
      id: type,
      label: type,
      badge: type,
      color: 'var(--gk-muted)'
    }
  )
}

function createDraftRuleFromSeed(seed: ProxyRuleDraftSeed): ProxyRule {
  const cleanUrl = (seed.url || '').split('?')[0] || `https://${seed.host}${seed.path || '/'}`
  const meta = ruleTypeMeta(seed.type)
  const hopHeaders = new Set(['content-length', 'transfer-encoding', 'content-encoding', 'connection'])
  const mockHeaders: ProxyKeyValue[] = (seed.headers || [])
    .filter((h) => h.key && !h.key.startsWith(':') && !hopHeaders.has(h.key.toLowerCase()))
    .map((h) => ({ ...h }))

  if (seed.type === 'mock' && !mockHeaders.some((h) => h.key.toLowerCase() === 'content-type')) {
    mockHeaders.unshift({ key: 'Content-Type', value: seed.contentType || 'application/json; charset=utf-8' })
  }

  return normalizeRule({
    id: makeId('rule'),
    name: `${meta.badge} · ${seed.host || 'rule'}${seed.path ? seed.path.split('?')[0].slice(0, 28) : ''}`,
    enabled: true,
    type: seed.type,
    methods: seed.method ? [seed.method.toUpperCase()] : [],
    matchType: 'wildcard',
    pattern: cleanUrl,
    targetUrl: seed.type === 'map_remote' ? cleanUrl : '',
    preservePath: true,
    mockStatus: seed.status && seed.status >= 100 ? seed.status : 200,
    mockHeaders,
    mockBody: seed.type === 'mock' ? seed.body || '' : ''
  })
}

function hydrateFromStore() {
  const groups = cloneGroups(proxy.config.ruleGroups)
  dirty.value = false
  addingGroup.value = false
  renamingGroupId.value = ''

  if (props.draftSeed) {
    if (groups.length === 0) {
      groups.push({
        id: makeId('grp'),
        name: '默认规则分组',
        enabled: true,
        rules: []
      })
    }
    const targetGroup = groups.find((g) => g.enabled) || groups[0]
    const draftRule = createDraftRuleFromSeed(props.draftSeed)
    targetGroup.rules.push(draftRule)
    localGroups.value = groups
    selectedGroupId.value = targetGroup.id
    selectedRuleId.value = draftRule.id
    dirty.value = true
    return
  }

  localGroups.value = groups
  if (groups.length > 0) {
    const keepGroup = groups.find((g) => g.id === selectedGroupId.value) || groups[0]
    selectedGroupId.value = keepGroup.id
    selectedRuleId.value = keepGroup.rules[0]?.id || ''
  } else {
    selectedGroupId.value = ''
    selectedRuleId.value = ''
  }
}

watch(
  () => [props.open, props.draftSeed] as const,
  ([isOpen]) => {
    if (isOpen) {
      hydrateFromStore()
    }
  },
  { immediate: true }
)

const activeGroup = computed<ProxyRuleGroup | null>(
  () => localGroups.value.find((g) => g.id === selectedGroupId.value) || null
)

const activeRule = computed<ProxyRule | null>(() => {
  const grp = activeGroup.value
  if (!grp) return null
  return grp.rules.find((r) => r.id === selectedRuleId.value) || null
})

function markDirty() {
  dirty.value = true
}

function selectGroup(groupId: string) {
  selectedGroupId.value = groupId
  const grp = localGroups.value.find((g) => g.id === groupId)
  selectedRuleId.value = grp?.rules[0]?.id || ''
}

function startAddGroup() {
  addingGroup.value = true
  newGroupName.value = `规则分组 ${localGroups.value.length + 1}`
}

function confirmAddGroup() {
  const name = newGroupName.value.trim()
  if (!name) return
  const grp: ProxyRuleGroup = {
    id: makeId('grp'),
    name,
    enabled: true,
    rules: []
  }
  localGroups.value.push(grp)
  selectedGroupId.value = grp.id
  selectedRuleId.value = ''
  addingGroup.value = false
  newGroupName.value = ''
  markDirty()
}

function toggleGroupEnabled(group: ProxyRuleGroup) {
  group.enabled = !group.enabled
  markDirty()
}

function startRenameGroup(group: ProxyRuleGroup) {
  renamingGroupId.value = group.id
  renameGroupInput.value = group.name
}

function commitRenameGroup(group: ProxyRuleGroup) {
  const trimmed = renameGroupInput.value.trim()
  if (trimmed) {
    group.name = trimmed
    markDirty()
  }
  renamingGroupId.value = ''
}

function deleteGroup(groupId: string) {
  const idx = localGroups.value.findIndex((g) => g.id === groupId)
  if (idx < 0) return
  localGroups.value.splice(idx, 1)
  if (selectedGroupId.value === groupId) {
    const fallback = localGroups.value[Math.max(0, idx - 1)] || localGroups.value[0] || null
    selectedGroupId.value = fallback?.id || ''
    selectedRuleId.value = fallback?.rules[0]?.id || ''
  }
  markDirty()
}

function addRule(type: ProxyRuleType = 'mock') {
  if (!activeGroup.value) {
    const grp: ProxyRuleGroup = {
      id: makeId('grp'),
      name: '默认规则分组',
      enabled: true,
      rules: []
    }
    localGroups.value.push(grp)
    selectedGroupId.value = grp.id
  }
  const grp = activeGroup.value
  if (!grp) return
  const rule = normalizeRule({
    id: makeId('rule'),
    name: `${ruleTypeMeta(type).badge} 规则 ${grp.rules.length + 1}`,
    enabled: true,
    type,
    matchType: 'wildcard',
    pattern: 'https://*'
  })
  grp.rules.push(rule)
  selectedRuleId.value = rule.id
  markDirty()
}

function toggleRuleEnabled(rule: ProxyRule) {
  rule.enabled = !rule.enabled
  markDirty()
}

function moveRule(index: number, delta: -1 | 1) {
  const grp = activeGroup.value
  if (!grp) return
  const targetIdx = index + delta
  if (targetIdx < 0 || targetIdx >= grp.rules.length) return
  const [item] = grp.rules.splice(index, 1)
  grp.rules.splice(targetIdx, 0, item)
  markDirty()
}

function deleteRule(ruleId: string) {
  const grp = activeGroup.value
  if (!grp) return
  const idx = grp.rules.findIndex((r) => r.id === ruleId)
  if (idx < 0) return
  grp.rules.splice(idx, 1)
  if (selectedRuleId.value === ruleId) {
    selectedRuleId.value = grp.rules[Math.max(0, idx - 1)]?.id || grp.rules[0]?.id || ''
  }
  markDirty()
}

function toggleMethod(rule: ProxyRule, method: string) {
  if (!rule.methods) rule.methods = []
  if (method === 'ALL') {
    rule.methods = []
    markDirty()
    return
  }
  const idx = rule.methods.indexOf(method)
  if (idx >= 0) {
    rule.methods.splice(idx, 1)
  } else {
    rule.methods.push(method)
  }
  markDirty()
}

function addMockHeader(rule: ProxyRule) {
  if (!rule.mockHeaders) rule.mockHeaders = []
  rule.mockHeaders.push({ key: '', value: '' })
  markDirty()
}

function removeMockHeader(rule: ProxyRule, idx: number) {
  rule.mockHeaders?.splice(idx, 1)
  markDirty()
}

function formatMockBodyJson(rule: ProxyRule) {
  const raw = (rule.mockBody || '').trim()
  if (!raw) return
  try {
    rule.mockBody = JSON.stringify(JSON.parse(raw), null, 2)
    markDirty()
  } catch {
    emit('toast', { type: 'warning', message: 'Mock Body 不是合法 JSON，无法格式化' })
  }
}

function addModRow(list: ProxyHeaderMod[] | undefined, assign: (next: ProxyHeaderMod[]) => void) {
  const next = list ? [...list] : []
  next.push({ op: 'set', key: '', value: '' })
  assign(next)
  markDirty()
}

function removeModRow(list: ProxyHeaderMod[] | undefined, idx: number) {
  list?.splice(idx, 1)
  markDirty()
}

function ensureBodyMod(rule: ProxyRule): ProxyBodyMod {
  if (!rule.bodyMod) {
    rule.bodyMod = defaultBodyMod()
  }
  return rule.bodyMod
}

async function pickLocalTarget(rule: ProxyRule, isDir: boolean) {
  try {
    const picked = isDir ? await api.proxyPickLocalDir() : await api.proxyPickLocalFile()
    if (picked) {
      rule.localPath = picked
      rule.isDir = isDir
      markDirty()
    }
  } catch (err) {
    emit('toast', {
      type: 'error',
      message: `选择本地${isDir ? '目录' : '文件'}失败：${err instanceof Error ? err.message : String(err)}`
    })
  }
}

function sanitizeGroupsForSave(): ProxyRuleGroup[] {
  return localGroups.value.map((g) => ({
    ...g,
    name: g.name.trim() || '未命名分组',
    rules: g.rules.map((r) => {
      const mockCode = Number(r.mockStatus)
      const rewriteCode = Number(r.rewriteStatus)
      return {
        ...r,
        name: r.name.trim() || `${ruleTypeMeta(r.type).badge} 规则`,
        pattern: r.pattern.trim(),
        targetUrl: r.targetUrl?.trim(),
        localPath: r.localPath?.trim(),
        mockStatus: Number.isFinite(mockCode) && mockCode >= 100 && mockCode <= 599 ? Math.round(mockCode) : 200,
        rewriteStatus:
          Number.isFinite(rewriteCode) && rewriteCode >= 100 && rewriteCode <= 599 ? Math.round(rewriteCode) : 0,
        mockHeaders: (r.mockHeaders || []).filter((h) => h.key.trim() !== ''),
        headerMods: (r.headerMods || []).filter((m) => m.key.trim() !== ''),
        queryMods: (r.queryMods || []).filter((m) => m.key.trim() !== '')
      }
    })
  }))
}

async function saveAllRules() {
  for (const g of localGroups.value) {
    for (const r of g.rules) {
      if (r.enabled && !r.pattern.trim()) {
        selectedGroupId.value = g.id
        selectedRuleId.value = r.id
        emit('toast', { type: 'warning', message: `启用中的规则「${r.name}」必须填写 URL 匹配表达式` })
        return
      }
      if (r.enabled && r.matchType === 'regex') {
        try {
          new RegExp(r.pattern.trim())
        } catch (err) {
          selectedGroupId.value = g.id
          selectedRuleId.value = r.id
          emit('toast', {
            type: 'warning',
            message: `规则「${r.name}」的 URL 正则表达式语法无效：${err instanceof Error ? err.message : String(err)}`
          })
          return
        }
      }
      if (
        r.enabled &&
        (r.type === 'rewrite_request' || r.type === 'rewrite_response') &&
        r.bodyMod?.mode === 'regex_replace' &&
        r.bodyMod.find
      ) {
        try {
          new RegExp(r.bodyMod.find)
        } catch (err) {
          selectedGroupId.value = g.id
          selectedRuleId.value = r.id
          emit('toast', {
            type: 'warning',
            message: `规则「${r.name}」的 Body 替换正则表达式语法无效：${err instanceof Error ? err.message : String(err)}`
          })
          return
        }
      }
      if (r.enabled && r.type === 'map_remote' && !r.targetUrl?.trim()) {
        selectedGroupId.value = g.id
        selectedRuleId.value = r.id
        emit('toast', { type: 'warning', message: `Map Remote 规则「${r.name}」必须填写目标 URL` })
        return
      }
      if (r.enabled && r.type === 'map_local' && !r.localPath?.trim()) {
        selectedGroupId.value = g.id
        selectedRuleId.value = r.id
        emit('toast', { type: 'warning', message: `Map Local 规则「${r.name}」必须指定本地文件或目录` })
        return
      }
    }
  }

  saving.value = true
  try {
    const payload = sanitizeGroupsForSave()
    await proxy.saveRuleGroups(payload)
    if (proxy.errorMessage) {
      emit('toast', { type: 'error', message: `保存规则失败：${proxy.errorMessage}` })
      return
    }
    dirty.value = false
    emit('toast', { type: 'success', message: '抓包规则已保存并实时热生效' })
    emit('close')
  } finally {
    saving.value = false
  }
}

async function enableBreakpointMasterQuick() {
  await proxy.saveConfig({ ...proxy.config, breakpointsEnabled: true })
  if (!proxy.errorMessage) {
    emit('toast', { type: 'info', message: '已开启实时断点总开关' })
  }
}

const totalRuleCount = computed(() =>
  localGroups.value.reduce((acc, g) => acc + g.rules.length, 0)
)
</script>

<template>
  <div
    v-if="open"
    class="fixed inset-0 z-40 flex justify-end"
    style="background: rgba(0, 0, 0, 0.45); backdrop-filter: blur(2px);"
    @click.self="emit('close')"
  >
    <div
      class="w-[920px] max-w-[96vw] h-full border-l flex flex-col text-xs shadow-2xl overflow-hidden"
      style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
    >
      <!-- Header -->
      <div
        class="px-4 py-3 border-b flex items-center justify-between gap-2 shrink-0"
        style="background: var(--gk-toolbar); border-color: var(--gk-border);"
      >
        <div class="flex items-center gap-2 min-w-0">
          <span class="text-sm font-semibold">抓包拦截与改写规则库</span>
          <span
            class="px-1.5 py-0.5 rounded font-mono-code text-[11px]"
            style="background: var(--gk-inset); color: var(--gk-teal); border: 1px solid var(--gk-border);"
          >
            {{ localGroups.length }} 分组 · {{ totalRuleCount }} 条
          </span>
          <span
            v-if="dirty"
            class="px-1.5 py-0.5 rounded text-[11px] font-medium"
            style="background: rgba(226, 164, 59, 0.18); color: var(--gk-amber);"
          >
            有未保存修改
          </span>
        </div>
        <div class="flex items-center gap-2 shrink-0">
          <button
            type="button"
            class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
            style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
            @click="emit('close')"
          >
            取消
          </button>
          <button
            type="button"
            class="px-3 py-1 rounded font-semibold cursor-pointer disabled:opacity-50"
            style="background: var(--gk-blue); color: #ffffff;"
            :disabled="saving"
            @click="saveAllRules"
          >
            {{ saving ? '保存中...' : '保存并生效' }}
          </button>
        </div>
      </div>

      <!-- 6-Stage Execution Pipeline Banner -->
      <div
        class="px-4 py-2 border-b flex flex-wrap items-center gap-1.5 shrink-0 text-[11px]"
        style="background: var(--gk-left); border-color: var(--gk-divider);"
      >
        <span class="font-semibold mr-1" style="color: var(--gk-dim);">执行顺序：</span>
        <template v-for="(stage, idx) in PIPELINE_STAGES" :key="stage">
          <span
            class="px-2 py-0.5 rounded font-medium"
            style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
          >
            {{ stage }}
          </span>
          <span v-if="idx < PIPELINE_STAGES.length - 1" style="color: var(--gk-dim);">→</span>
        </template>
      </div>

      <!-- Main Split Workspace -->
      <div class="flex-1 min-h-0 flex overflow-hidden">
        <!-- Left Column: Groups & Rules Priority List -->
        <aside
          class="w-[300px] shrink-0 border-r flex flex-col min-h-0 overflow-hidden"
          style="background: var(--gk-left); border-color: var(--gk-border);"
        >
          <!-- Groups section -->
          <div class="border-b flex flex-col max-h-[42%] min-h-[150px]" style="border-color: var(--gk-border);">
            <div
              class="px-3 py-1.5 border-b flex items-center justify-between shrink-0"
              style="border-color: var(--gk-divider);"
            >
              <span class="font-semibold text-[11px]" style="color: var(--gk-dim);">规则分组</span>
              <button
                type="button"
                class="px-1.5 py-0.5 rounded text-[11px] hover:bg-[var(--gk-hover)] cursor-pointer"
                style="color: var(--gk-blue);"
                @click="startAddGroup"
              >
                + 新建分组
              </button>
            </div>

            <div v-if="addingGroup" class="p-2 border-b flex items-center gap-1" style="border-color: var(--gk-divider);">
              <input
                v-model="newGroupName"
                type="text"
                placeholder="分组名称..."
                class="flex-1 min-w-0 px-2 py-1 rounded text-xs focus:outline-none"
                style="background: var(--gk-inset); border: 1px solid var(--gk-blue); color: var(--gk-text);"
                @keyup.enter="confirmAddGroup"
                @keyup.esc="addingGroup = false"
              />
              <button
                type="button"
                class="px-2 py-1 rounded text-[11px] font-semibold cursor-pointer"
                style="background: var(--gk-blue); color: #fff;"
                @click="confirmAddGroup"
              >
                添加
              </button>
            </div>

            <div class="flex-1 min-h-0 overflow-y-auto p-1.5 space-y-1">
              <div
                v-if="localGroups.length === 0"
                class="py-6 text-center text-[11px]"
                style="color: var(--gk-dim);"
              >
                暂无规则分组，请点击「+ 新建分组」
              </div>

              <div
                v-for="group in localGroups"
                :key="group.id"
                class="px-2 py-1.5 rounded flex items-center gap-1.5 cursor-pointer hover:bg-[var(--gk-hover)] transition-colors"
                :style="
                  group.id === selectedGroupId
                    ? 'background: var(--gk-select); border: 1px solid rgba(76, 139, 245, 0.35);'
                    : 'border: 1px solid transparent;'
                "
                @click="selectGroup(group.id)"
              >
                <UiCheckbox :checked="group.enabled" @toggle="toggleGroupEnabled(group)" />
                <input
                  v-if="renamingGroupId === group.id"
                  v-model="renameGroupInput"
                  type="text"
                  class="flex-1 min-w-0 px-1.5 py-0.5 rounded text-xs focus:outline-none"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-blue); color: var(--gk-text);"
                  @click.stop
                  @keyup.enter="commitRenameGroup(group)"
                  @blur="commitRenameGroup(group)"
                />
                <span
                  v-else
                  class="flex-1 min-w-0 truncate font-medium"
                  :style="{ color: group.enabled ? 'var(--gk-text)' : 'var(--gk-dim)' }"
                  @dblclick.stop="startRenameGroup(group)"
                >
                  {{ group.name }}
                </span>
                <span class="font-mono-code text-[10.5px] shrink-0" style="color: var(--gk-dim);">
                  {{ group.rules.length }}
                </span>
                <button
                  type="button"
                  class="px-1 text-[11px] hover:text-[var(--gk-text)] cursor-pointer"
                  style="color: var(--gk-dim);"
                  title="重命名分组"
                  @click.stop="startRenameGroup(group)"
                >
                  ✎
                </button>
                <button
                  type="button"
                  class="px-1 text-[11px] hover:text-[var(--gk-red)] cursor-pointer"
                  style="color: var(--gk-dim);"
                  title="删除分组"
                  @click.stop="deleteGroup(group.id)"
                >
                  ×
                </button>
              </div>
            </div>
          </div>

          <!-- Rules inside selected group -->
          <div class="flex-1 min-h-0 flex flex-col overflow-hidden">
            <div
              class="px-3 py-1.5 border-b flex items-center justify-between shrink-0"
              style="border-color: var(--gk-divider);"
            >
              <span class="font-semibold text-[11px] truncate" style="color: var(--gk-dim);">
                {{ activeGroup ? `规则列表 · ${activeGroup.name}` : '规则列表' }}
              </span>
              <button
                type="button"
                class="px-1.5 py-0.5 rounded text-[11px] hover:bg-[var(--gk-hover)] cursor-pointer shrink-0"
                style="color: var(--gk-teal);"
                @click="addRule('mock')"
              >
                + 新增规则
              </button>
            </div>

            <div class="flex-1 min-h-0 overflow-y-auto p-1.5 space-y-1">
              <div
                v-if="!activeGroup || activeGroup.rules.length === 0"
                class="py-8 text-center text-[11px] px-3 space-y-2"
                style="color: var(--gk-dim);"
              >
                <div>当前分组暂无规则</div>
                <button
                  type="button"
                  class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
                  style="border: 1px solid var(--gk-border); color: var(--gk-text);"
                  @click="addRule('mock')"
                >
                  创建第一条规则
                </button>
              </div>

              <div
                v-for="(rule, idx) in activeGroup?.rules || []"
                :key="rule.id"
                class="p-2 rounded border cursor-pointer transition-colors space-y-1"
                :style="
                  rule.id === selectedRuleId
                    ? 'background: var(--gk-select); border-color: rgba(76, 139, 245, 0.45);'
                    : 'background: var(--gk-inset); border-color: var(--gk-divider);'
                "
                @click="selectedRuleId = rule.id"
              >
                <div class="flex items-center gap-1.5">
                  <UiCheckbox :checked="rule.enabled" @toggle="toggleRuleEnabled(rule)" />
                  <span
                    class="px-1.5 py-0 rounded text-[10px] font-semibold shrink-0"
                    :style="{
                      background: 'var(--gk-toolbar)',
                      color: ruleTypeMeta(rule.type).color,
                      border: '1px solid var(--gk-border)'
                    }"
                  >
                    {{ ruleTypeMeta(rule.type).badge }}
                  </span>
                  <span
                    class="flex-1 min-w-0 truncate font-medium"
                    :style="{ color: rule.enabled ? 'var(--gk-text)' : 'var(--gk-dim)' }"
                  >
                    {{ rule.name || '未命名规则' }}
                  </span>
                  <button
                    type="button"
                    class="px-1 text-[11px] disabled:opacity-30 cursor-pointer"
                    style="color: var(--gk-muted);"
                    title="上移优先级"
                    :disabled="idx === 0"
                    @click.stop="moveRule(idx, -1)"
                  >
                    ↑
                  </button>
                  <button
                    type="button"
                    class="px-1 text-[11px] disabled:opacity-30 cursor-pointer"
                    style="color: var(--gk-muted);"
                    title="下移优先级"
                    :disabled="idx === (activeGroup?.rules.length || 0) - 1"
                    @click.stop="moveRule(idx, 1)"
                  >
                    ↓
                  </button>
                  <button
                    type="button"
                    class="px-1 text-[11px] hover:text-[var(--gk-red)] cursor-pointer"
                    style="color: var(--gk-dim);"
                    title="删除规则"
                    @click.stop="deleteRule(rule.id)"
                  >
                    ×
                  </button>
                </div>
                <div class="font-mono-code text-[10.5px] truncate pl-6" style="color: var(--gk-dim);">
                  {{ rule.pattern || '(未填写匹配 URL)' }}
                </div>
              </div>
            </div>
          </div>
        </aside>

        <!-- Right Column: Rule Detail Form -->
        <main class="flex-1 min-w-0 overflow-y-auto p-4 space-y-4">
          <div
            v-if="!activeRule"
            class="h-full flex flex-col items-center justify-center text-center gap-2"
            style="color: var(--gk-dim);"
          >
            <div>在左侧选择或新建一条规则即可开始配置</div>
            <div class="text-[11px]">支持 Map Remote、Map Local（文件/目录）、Mock、请求/响应改写与实时断点</div>
          </div>

          <template v-else>
            <!-- Basic Meta -->
            <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <label class="space-y-1">
                <span class="block text-[11px] font-medium" style="color: var(--gk-muted);">规则名称</span>
                <input
                  v-model="activeRule.name"
                  type="text"
                  class="w-full px-2.5 py-1.5 rounded text-xs focus:outline-none"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                  @input="markDirty"
                />
              </label>

              <label class="space-y-1">
                <span class="block text-[11px] font-medium" style="color: var(--gk-muted);">规则类型</span>
                <select
                  v-model="activeRule.type"
                  class="w-full px-2.5 py-1.5 rounded text-xs focus:outline-none cursor-pointer"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                  @change="markDirty"
                >
                  <option v-for="opt in RULE_TYPE_OPTIONS" :key="opt.id" :value="opt.id">
                    {{ opt.label }}
                  </option>
                </select>
              </label>
            </div>

            <!-- Match Conditions -->
            <div
              class="p-3 rounded-lg border space-y-3"
              style="background: var(--gk-left); border-color: var(--gk-border);"
            >
              <div class="flex items-center justify-between">
                <span class="font-semibold text-[11.5px]" style="color: var(--gk-text);">URL 与方法匹配条件</span>
                <label class="inline-flex items-center gap-1.5 cursor-pointer">
                  <UiCheckbox :checked="activeRule.enabled" @toggle="toggleRuleEnabled(activeRule)" />
                  <span style="color: var(--gk-muted);">启用此规则</span>
                </label>
              </div>

              <div class="flex items-center gap-2">
                <select
                  v-model="activeRule.matchType"
                  class="w-36 shrink-0 px-2 py-1.5 rounded text-xs focus:outline-none cursor-pointer"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                  @change="markDirty"
                >
                  <option v-for="mt in MATCH_TYPE_OPTIONS" :key="mt.id" :value="mt.id">
                    {{ mt.label }}
                  </option>
                </select>
                <input
                  v-model="activeRule.pattern"
                  type="text"
                  placeholder="例如：https://api.example.com/v1/*"
                  class="flex-1 min-w-0 px-2.5 py-1.5 rounded font-mono-code text-xs focus:outline-none"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                  @input="markDirty"
                />
              </div>

              <div class="flex flex-wrap items-center gap-1.5">
                <span class="text-[11px] mr-1" style="color: var(--gk-dim);">请求方法：</span>
                <button
                  type="button"
                  class="px-2 py-0.5 rounded text-[11px] cursor-pointer"
                  :style="
                    activeRule.methods.length === 0
                      ? 'background: var(--gk-select); color: var(--gk-text); border: 1px solid var(--gk-blue); font-weight: 600;'
                      : 'background: var(--gk-inset); color: var(--gk-muted); border: 1px solid var(--gk-border);'
                  "
                  @click="toggleMethod(activeRule, 'ALL')"
                >
                  全部
                </button>
                <button
                  v-for="m in HTTP_METHODS"
                  :key="m"
                  type="button"
                  class="px-2 py-0.5 rounded font-mono-code text-[11px] cursor-pointer"
                  :style="
                    activeRule.methods.includes(m)
                      ? 'background: var(--gk-select); color: var(--gk-text); border: 1px solid var(--gk-blue); font-weight: 600;'
                      : 'background: var(--gk-inset); color: var(--gk-muted); border: 1px solid var(--gk-border);'
                  "
                  @click="toggleMethod(activeRule, m)"
                >
                  {{ m }}
                </button>
              </div>
            </div>

            <!-- Type 1: Map Remote -->
            <div
              v-if="activeRule.type === 'map_remote'"
              class="p-3 rounded-lg border space-y-3"
              style="background: var(--gk-left); border-color: var(--gk-border);"
            >
              <div class="font-semibold" style="color: var(--gk-blue);">Map Remote 远程重定向</div>
              <label class="block space-y-1">
                <span class="block text-[11px]" style="color: var(--gk-muted);">目标地址 (Target URL)</span>
                <input
                  v-model="activeRule.targetUrl"
                  type="text"
                  placeholder="http://127.0.0.1:8080/api"
                  class="w-full px-2.5 py-1.5 rounded font-mono-code text-xs focus:outline-none"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                  @input="markDirty"
                />
              </label>
              <div
                class="flex items-center gap-2 cursor-pointer"
                @click="activeRule.preservePath = !activeRule.preservePath; markDirty()"
              >
                <UiCheckbox
                  :checked="Boolean(activeRule.preservePath)"
                  @toggle="activeRule.preservePath = !activeRule.preservePath; markDirty()"
                />
                <span>保留原请求路径与 Query 参数 (Preserve Path)</span>
              </div>
            </div>

            <!-- Type 2: Map Local -->
            <div
              v-else-if="activeRule.type === 'map_local'"
              class="p-3 rounded-lg border space-y-3"
              style="background: var(--gk-left); border-color: var(--gk-border);"
            >
              <div class="font-semibold" style="color: var(--gk-teal);">Map Local 本地文件 / 目录映射</div>

              <div class="flex items-center gap-2">
                <button
                  type="button"
                  class="px-2.5 py-1 rounded text-[11.5px] cursor-pointer"
                  :style="
                    !activeRule.isDir
                      ? 'background: var(--gk-select); color: var(--gk-text); border: 1px solid var(--gk-teal); font-weight: 600;'
                      : 'background: var(--gk-inset); color: var(--gk-muted); border: 1px solid var(--gk-border);'
                  "
                  @click="activeRule.isDir = false; markDirty()"
                >
                  单文件映射
                </button>
                <button
                  type="button"
                  class="px-2.5 py-1 rounded text-[11.5px] cursor-pointer"
                  :style="
                    activeRule.isDir
                      ? 'background: var(--gk-select); color: var(--gk-text); border: 1px solid var(--gk-teal); font-weight: 600;'
                      : 'background: var(--gk-inset); color: var(--gk-muted); border: 1px solid var(--gk-border);'
                  "
                  @click="activeRule.isDir = true; markDirty()"
                >
                  本地目录映射
                </button>
              </div>

              <div class="flex items-center gap-2">
                <input
                  v-model="activeRule.localPath"
                  type="text"
                  :placeholder="activeRule.isDir ? '/path/to/local/dist' : '/path/to/mock.json'"
                  class="flex-1 min-w-0 px-2.5 py-1.5 rounded font-mono-code text-xs focus:outline-none"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                  @input="markDirty"
                />
                <button
                  type="button"
                  class="px-2.5 py-1.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer shrink-0"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                  @click="pickLocalTarget(activeRule, false)"
                >
                  选择文件
                </button>
                <button
                  type="button"
                  class="px-2.5 py-1.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer shrink-0"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                  @click="pickLocalTarget(activeRule, true)"
                >
                  选择目录
                </button>
              </div>
              <div class="text-[11px]" style="color: var(--gk-dim);">
                {{
                  activeRule.isDir
                    ? '目录模式下会将通配符 * 之后的相对路径拼接到本地目录中（自动阻断 .. 路径穿越）。'
                    : '文件模式下直接返回该本地文件，并根据扩展名自动识别 Content-Type。'
                }}
              </div>
            </div>

            <!-- Type 3: Mock -->
            <div
              v-else-if="activeRule.type === 'mock'"
              class="p-3 rounded-lg border space-y-3"
              style="background: var(--gk-left); border-color: var(--gk-border);"
            >
              <div class="flex items-center justify-between">
                <span class="font-semibold" style="color: var(--gk-green);">Mock 响应配置</span>
                <label class="inline-flex items-center gap-2">
                  <span class="text-[11px]" style="color: var(--gk-muted);">状态码</span>
                  <input
                    v-model.number="activeRule.mockStatus"
                    type="number"
                    min="100"
                    max="599"
                    class="w-20 px-2 py-1 rounded font-mono-code text-xs focus:outline-none"
                    style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                    @input="markDirty"
                  />
                </label>
              </div>

              <!-- Mock Headers -->
              <div class="space-y-1.5">
                <div class="flex items-center justify-between">
                  <span class="text-[11px]" style="color: var(--gk-muted);">响应 Headers</span>
                  <button
                    type="button"
                    class="text-[11px] hover:underline cursor-pointer"
                    style="color: var(--gk-blue);"
                    @click="addMockHeader(activeRule)"
                  >
                    + 添加 Header
                  </button>
                </div>
                <div v-if="!activeRule.mockHeaders?.length" class="text-[11px]" style="color: var(--gk-dim);">
                  未显式设置 Content-Type 时，将自动识别 JSON / 纯文本类型。
                </div>
                <div
                  v-for="(kv, idx) in activeRule.mockHeaders || []"
                  :key="idx"
                  class="flex items-center gap-1.5"
                >
                  <input
                    v-model="kv.key"
                    type="text"
                    placeholder="Header Name"
                    class="w-44 px-2 py-1 rounded font-mono-code text-xs focus:outline-none"
                    style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                    @input="markDirty"
                  />
                  <input
                    v-model="kv.value"
                    type="text"
                    placeholder="Header Value"
                    class="flex-1 min-w-0 px-2 py-1 rounded font-mono-code text-xs focus:outline-none"
                    style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                    @input="markDirty"
                  />
                  <button
                    type="button"
                    class="px-1.5 py-1 rounded hover:text-[var(--gk-red)] cursor-pointer"
                    style="color: var(--gk-dim);"
                    @click="removeMockHeader(activeRule, idx)"
                  >
                    ×
                  </button>
                </div>
              </div>

              <!-- Mock Body -->
              <div class="space-y-1.5">
                <div class="flex items-center justify-between">
                  <span class="text-[11px]" style="color: var(--gk-muted);">响应 Body</span>
                  <button
                    type="button"
                    class="text-[11px] hover:underline cursor-pointer"
                    style="color: var(--gk-teal);"
                    @click="formatMockBodyJson(activeRule)"
                  >
                    格式化 JSON
                  </button>
                </div>
                <textarea
                  v-model="activeRule.mockBody"
                  rows="8"
                  placeholder='{"code": 0, "message": "mocked"}'
                  class="w-full px-2.5 py-2 rounded font-mono-code text-xs focus:outline-none resize-y"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                  @input="markDirty"
                />
              </div>
            </div>

            <!-- Type 4 & 5: Rewrite Request / Response -->
            <div
              v-else-if="activeRule.type === 'rewrite_request' || activeRule.type === 'rewrite_response'"
              class="p-3 rounded-lg border space-y-4"
              style="background: var(--gk-left); border-color: var(--gk-border);"
            >
              <div class="flex items-center justify-between">
                <span class="font-semibold" style="color: var(--gk-purple);">
                  {{ activeRule.type === 'rewrite_request' ? 'Rewrite Request 请求改写' : 'Rewrite Response 响应改写' }}
                </span>
                <label v-if="activeRule.type === 'rewrite_response'" class="inline-flex items-center gap-2">
                  <span class="text-[11px]" style="color: var(--gk-muted);">重写状态码（0 表示不改）</span>
                  <input
                    v-model.number="activeRule.rewriteStatus"
                    type="number"
                    min="0"
                    max="599"
                    class="w-20 px-2 py-1 rounded font-mono-code text-xs focus:outline-none"
                    style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                    @input="markDirty"
                  />
                </label>
              </div>

              <!-- Header Mods -->
              <div class="space-y-1.5">
                <div class="flex items-center justify-between">
                  <span class="text-[11px] font-medium" style="color: var(--gk-muted);">Header 改写</span>
                  <button
                    type="button"
                    class="text-[11px] hover:underline cursor-pointer"
                    style="color: var(--gk-blue);"
                    @click="addModRow(activeRule.headerMods, (next) => { if (activeRule) activeRule.headerMods = next })"
                  >
                    + 添加 Header 规则
                  </button>
                </div>
                <div
                  v-for="(mod, idx) in activeRule.headerMods || []"
                  :key="idx"
                  class="flex items-center gap-1.5"
                >
                  <select
                    v-model="mod.op"
                    class="w-28 px-2 py-1 rounded text-xs focus:outline-none cursor-pointer"
                    style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                    @change="markDirty"
                  >
                    <option v-for="op in HEADER_OP_OPTIONS" :key="op.id" :value="op.id">{{ op.label }}</option>
                  </select>
                  <input
                    v-model="mod.key"
                    type="text"
                    placeholder="Header Key"
                    class="w-40 px-2 py-1 rounded font-mono-code text-xs focus:outline-none"
                    style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                    @input="markDirty"
                  />
                  <input
                    v-model="mod.value"
                    type="text"
                    :disabled="mod.op === 'remove'"
                    :placeholder="mod.op === 'remove' ? '(删除无需填写值)' : 'Value'"
                    class="flex-1 min-w-0 px-2 py-1 rounded font-mono-code text-xs focus:outline-none disabled:opacity-45"
                    style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                    @input="markDirty"
                  />
                  <button
                    type="button"
                    class="px-1.5 py-1 hover:text-[var(--gk-red)] cursor-pointer"
                    style="color: var(--gk-dim);"
                    @click="removeModRow(activeRule.headerMods, idx)"
                  >
                    ×
                  </button>
                </div>
              </div>

              <!-- Query Mods (Request only) -->
              <div v-if="activeRule.type === 'rewrite_request'" class="space-y-1.5">
                <div class="flex items-center justify-between">
                  <span class="text-[11px] font-medium" style="color: var(--gk-muted);">Query 参数改写</span>
                  <button
                    type="button"
                    class="text-[11px] hover:underline cursor-pointer"
                    style="color: var(--gk-blue);"
                    @click="addModRow(activeRule.queryMods, (next) => { if (activeRule) activeRule.queryMods = next })"
                  >
                    + 添加 Query 规则
                  </button>
                </div>
                <div
                  v-for="(mod, idx) in activeRule.queryMods || []"
                  :key="idx"
                  class="flex items-center gap-1.5"
                >
                  <select
                    v-model="mod.op"
                    class="w-28 px-2 py-1 rounded text-xs focus:outline-none cursor-pointer"
                    style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                    @change="markDirty"
                  >
                    <option v-for="op in HEADER_OP_OPTIONS" :key="op.id" :value="op.id">{{ op.label }}</option>
                  </select>
                  <input
                    v-model="mod.key"
                    type="text"
                    placeholder="Query Key"
                    class="w-40 px-2 py-1 rounded font-mono-code text-xs focus:outline-none"
                    style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                    @input="markDirty"
                  />
                  <input
                    v-model="mod.value"
                    type="text"
                    :disabled="mod.op === 'remove'"
                    :placeholder="mod.op === 'remove' ? '(删除无需填写值)' : 'Value'"
                    class="flex-1 min-w-0 px-2 py-1 rounded font-mono-code text-xs focus:outline-none disabled:opacity-45"
                    style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                    @input="markDirty"
                  />
                  <button
                    type="button"
                    class="px-1.5 py-1 hover:text-[var(--gk-red)] cursor-pointer"
                    style="color: var(--gk-dim);"
                    @click="removeModRow(activeRule.queryMods, idx)"
                  >
                    ×
                  </button>
                </div>
              </div>

              <!-- Body Mod -->
              <div class="space-y-2">
                <div class="flex items-center justify-between">
                  <span class="text-[11px] font-medium" style="color: var(--gk-muted);">Body 改写</span>
                  <select
                    :value="ensureBodyMod(activeRule).mode"
                    class="px-2 py-1 rounded text-xs focus:outline-none cursor-pointer"
                    style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                    @change="ensureBodyMod(activeRule).mode = ($event.target as HTMLSelectElement).value; markDirty()"
                  >
                    <option v-for="bm in BODY_MOD_OPTIONS" :key="bm.id" :value="bm.id">{{ bm.label }}</option>
                  </select>
                </div>

                <textarea
                  v-if="ensureBodyMod(activeRule).mode === 'replace_all'"
                  v-model="ensureBodyMod(activeRule).content"
                  rows="5"
                  placeholder="替换后的完整 Body 内容..."
                  class="w-full px-2.5 py-1.5 rounded font-mono-code text-xs focus:outline-none resize-y"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                  @input="markDirty"
                />

                <div
                  v-else-if="
                    ensureBodyMod(activeRule).mode === 'string_replace' ||
                    ensureBodyMod(activeRule).mode === 'regex_replace'
                  "
                  class="grid grid-cols-1 sm:grid-cols-2 gap-2"
                >
                  <label class="space-y-1">
                    <span class="block text-[11px]" style="color: var(--gk-dim);">
                      {{ ensureBodyMod(activeRule).mode === 'regex_replace' ? '查找正则' : '查找文本' }}
                    </span>
                    <input
                      v-model="ensureBodyMod(activeRule).find"
                      type="text"
                      class="w-full px-2 py-1 rounded font-mono-code text-xs focus:outline-none"
                      style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                      @input="markDirty"
                    />
                  </label>
                  <label class="space-y-1">
                    <span class="block text-[11px]" style="color: var(--gk-dim);">替换为</span>
                    <input
                      v-model="ensureBodyMod(activeRule).replace"
                      type="text"
                      class="w-full px-2 py-1 rounded font-mono-code text-xs focus:outline-none"
                      style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                      @input="markDirty"
                    />
                  </label>
                </div>
              </div>
            </div>

            <!-- Type 6 & 7: Breakpoint Request / Response -->
            <div
              v-else
              class="p-3 rounded-lg border space-y-2.5"
              style="background: var(--gk-left); border-color: var(--gk-border);"
            >
              <div class="font-semibold" style="color: var(--gk-amber);">
                {{ activeRule.type === 'breakpoint_request' ? '请求断点拦截规则' : '响应断点拦截规则' }}
              </div>
              <p class="leading-relaxed text-[11.5px]" style="color: var(--gk-muted);">
                {{
                  activeRule.type === 'breakpoint_request'
                    ? '匹配上方 URL 与 HTTP 方法的请求将在发往上游（或进入 Map Local / Mock）前暂停，允许你实时修改 Method、URL、Headers 和 Body，或直接中止请求。'
                    : '匹配上方 URL 与 HTTP 方法的响应将在返回客户端前暂停，允许你实时修改状态码、Headers 和响应 Body，或直接中止响应。'
                }}
              </p>
              <div
                v-if="!proxy.config.breakpointsEnabled"
                class="p-2 rounded border flex items-center justify-between gap-2"
                style="background: rgba(226, 164, 59, 0.14); border-color: rgba(226, 164, 59, 0.4); color: var(--gk-amber);"
              >
                <span>当前顶部「断点总开关」处于关闭状态，断点规则暂不会触发。</span>
                <button
                  type="button"
                  class="px-2 py-0.5 rounded font-semibold cursor-pointer shrink-0"
                  style="background: var(--gk-amber); color: #111;"
                  @click="enableBreakpointMasterQuick"
                >
                  立即开启
                </button>
              </div>
            </div>
          </template>
        </main>
      </div>
    </div>
  </div>
</template>
