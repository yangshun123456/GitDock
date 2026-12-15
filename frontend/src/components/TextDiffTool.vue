<script setup lang="ts">
import { computed, nextTick, reactive, ref } from 'vue'
import { useWorkspaceStore } from '../stores/workspace'
import {
  buildSideBySideDiff,
  collapseEqualRows,
  formatUnifiedDiff,
  normalizeJsonForDiff,
  type CollapsedDisplayItem
} from '../utils/textDiff'

const ws = useWorkspaceStore()

const leftInput = ref('')
const rightInput = ref('')
const inputsCollapsed = ref(false)
const jsonSortMode = ref(false)
const onlyChanges = ref(false)
const ignoreWhitespace = ref(false)
const ignoreCase = ref(false)
const expandedGaps = reactive<Record<string, boolean>>({})
const activeHunkCursor = ref(0)
const diffScrollRef = ref<HTMLElement | null>(null)

const leftJsonCheck = computed(() => normalizeJsonForDiff(leftInput.value, true))
const rightJsonCheck = computed(() => normalizeJsonForDiff(rightInput.value, true))

const effectiveLeft = computed(() => {
  if (jsonSortMode.value && leftJsonCheck.value.ok) {
    return leftJsonCheck.value.text
  }
  return leftInput.value
})

const effectiveRight = computed(() => {
  if (jsonSortMode.value && rightJsonCheck.value.ok) {
    return rightJsonCheck.value.text
  }
  return rightInput.value
})

const jsonModeWarning = computed(() => {
  if (!jsonSortMode.value) return ''
  const errs: string[] = []
  if (leftInput.value.trim() && !leftJsonCheck.value.ok) errs.push(`左侧非合法 JSON：${leftJsonCheck.value.error}`)
  if (rightInput.value.trim() && !rightJsonCheck.value.ok) errs.push(`右侧非合法 JSON：${rightJsonCheck.value.error}`)
  return errs.join('；')
})

const diffResult = computed(() =>
  buildSideBySideDiff(effectiveLeft.value, effectiveRight.value, {
    ignoreWhitespace: ignoreWhitespace.value,
    ignoreCase: ignoreCase.value
  })
)

const displayItems = computed<CollapsedDisplayItem[]>(() => {
  if (!onlyChanges.value) {
    return diffResult.value.rows.map((row) => ({ type: 'row', row }))
  }
  const collapsed = collapseEqualRows(diffResult.value.rows, 2)
  const out: CollapsedDisplayItem[] = []
  for (const item of collapsed) {
    if (item.type === 'gap' && expandedGaps[item.id]) {
      for (let idx = item.startRowIndex; idx <= item.endRowIndex; idx++) {
        out.push({ type: 'row', row: diffResult.value.rows[idx] })
      }
    } else {
      out.push(item)
    }
  }
  return out
})

const hasAnyInput = computed(() => leftInput.value.length > 0 || rightInput.value.length > 0)

function formatAndSortBothJson() {
  let updated = false
  if (leftInput.value.trim()) {
    const resL = normalizeJsonForDiff(leftInput.value, true)
    if (!resL.ok) {
      ws.showNotice({ type: 'warning', message: `左侧 JSON 解析失败：${resL.error}` })
      return
    }
    leftInput.value = resL.text
    updated = true
  }
  if (rightInput.value.trim()) {
    const resR = normalizeJsonForDiff(rightInput.value, true)
    if (!resR.ok) {
      ws.showNotice({ type: 'warning', message: `右侧 JSON 解析失败：${resR.error}` })
      return
    }
    rightInput.value = resR.text
    updated = true
  }
  if (updated) {
    ws.showNotice({ type: 'success', message: '已格式化并按 Key 递归排序两侧 JSON' }, 2500)
  }
}

function swapSides() {
  const tmp = leftInput.value
  leftInput.value = rightInput.value
  rightInput.value = tmp
}

function clearAll() {
  leftInput.value = ''
  rightInput.value = ''
  for (const k of Object.keys(expandedGaps)) delete expandedGaps[k]
  activeHunkCursor.value = 0
}

function fillJsonSample() {
  leftInput.value = JSON.stringify(
    {
      service: 'agent-gateway',
      version: '1.0.0',
      env: 'staging',
      timeoutMs: 3000,
      features: {
        streaming: true,
        retry: 2,
        cache: false
      },
      endpoints: ['http://172.16.40.101:8888', 'http://127.0.0.1:5173']
    },
    null,
    2
  )
  rightInput.value = JSON.stringify(
    {
      version: '1.1.0',
      service: 'agent-gateway',
      env: 'production',
      timeoutMs: 5000,
      features: {
        cache: true,
        retry: 3,
        streaming: true,
        metrics: true
      },
      endpoints: ['http://172.16.40.101:8888', 'https://api.example.com']
    },
    null,
    2
  )
  jsonSortMode.value = true
}

function jumpToHunk(delta: number) {
  const list = diffResult.value.changeIndices
  if (list.length === 0) return
  activeHunkCursor.value = (activeHunkCursor.value + delta + list.length) % list.length
  const targetRowIdx = list[activeHunkCursor.value]
  void nextTick(() => {
    const container = diffScrollRef.value
    if (!container) return
    const el = container.querySelector<HTMLElement>(`[data-diff-row="${targetRowIdx}"]`)
    el?.scrollIntoView({ block: 'center', behavior: 'smooth' })
  })
}

async function copyUnifiedPatch() {
  if (!hasAnyInput.value) return
  const patch = formatUnifiedDiff(diffResult.value.rows, '左侧 (A)', '右侧 (B)')
  try {
    await navigator.clipboard.writeText(patch)
    ws.showNotice({ type: 'success', message: '已复制 Unified Diff 补丁到剪贴板' }, 2500)
  } catch {
    ws.showNotice({ type: 'warning', message: '复制失败' })
  }
}

async function pasteToSide(side: 'left' | 'right') {
  try {
    const txt = await navigator.clipboard.readText()
    if (side === 'left') leftInput.value = txt
    else rightInput.value = txt
  } catch {
    ws.showNotice({ type: 'warning', message: '读取剪贴板失败，请直接在文本框内 Cmd/Ctrl+V 粘贴' }, 2500)
  }
}
</script>

<template>
  <section class="flex-1 flex flex-col min-w-0 min-h-0 overflow-hidden" style="background: var(--gk-canvas);">
    <!-- Top Toolbar -->
    <div
      class="px-4 py-2.5 border-b flex flex-wrap items-center justify-between gap-2 shrink-0 text-xs"
      style="background: var(--gk-left); border-color: var(--gk-divider);"
    >
      <div class="flex flex-wrap items-center gap-2">
        <span class="text-sm font-semibold mr-1" style="color: var(--gk-text);">文本 / JSON 对比</span>

        <button
          type="button"
          class="px-2.5 py-1 rounded font-medium cursor-pointer border transition-colors"
          :style="
            jsonSortMode
              ? 'background: rgba(63,182,198,0.2); border-color: var(--gk-teal); color: var(--gk-teal);'
              : 'background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text);'
          "
          title="开启后自动将两侧合法 JSON 格式化并递归排序 Key，只对比真实数据差异"
          @click="jsonSortMode = !jsonSortMode"
        >
          {{ jsonSortMode ? '✓ JSON 语义排序对比' : 'JSON 语义排序对比' }}
        </button>

        <button
          type="button"
          class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer border"
          style="border-color: var(--gk-border); color: var(--gk-text);"
          title="将两侧输入框内容直接格式化并按 Key 排序"
          @click="formatAndSortBothJson"
        >
          格式化并排序 Key
        </button>

        <div class="w-px h-4 mx-0.5" style="background: var(--gk-border);" />

        <button
          type="button"
          class="px-2 py-1 rounded cursor-pointer border transition-colors"
          :style="
            onlyChanges
              ? 'background: rgba(76,139,245,0.2); border-color: var(--gk-blue); color: #93c5fd;'
              : 'background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-muted);'
          "
          @click="onlyChanges = !onlyChanges"
        >
          仅看差异
        </button>
        <button
          type="button"
          class="px-2 py-1 rounded cursor-pointer border transition-colors"
          :style="
            ignoreWhitespace
              ? 'background: rgba(76,139,245,0.2); border-color: var(--gk-blue); color: #93c5fd;'
              : 'background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-muted);'
          "
          @click="ignoreWhitespace = !ignoreWhitespace"
        >
          忽略空白
        </button>
        <button
          type="button"
          class="px-2 py-1 rounded cursor-pointer border transition-colors"
          :style="
            ignoreCase
              ? 'background: rgba(76,139,245,0.2); border-color: var(--gk-blue); color: #93c5fd;'
              : 'background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-muted);'
          "
          @click="ignoreCase = !ignoreCase"
        >
          忽略大小写
        </button>
      </div>

      <div class="flex flex-wrap items-center gap-1.5">
        <button
          type="button"
          class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer border"
          style="border-color: var(--gk-border); color: var(--gk-muted);"
          @click="inputsCollapsed = !inputsCollapsed"
        >
          {{ inputsCollapsed ? '展开输入区' : '折叠输入区' }}
        </button>
        <button
          type="button"
          class="px-2 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer border"
          style="border-color: var(--gk-border); color: var(--gk-muted);"
          title="左右内容互换"
          @click="swapSides"
        >
          ⇄ 互换
        </button>
        <button
          type="button"
          class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer border"
          style="border-color: var(--gk-border); color: var(--gk-muted);"
          @click="fillJsonSample"
        >
          JSON 示例
        </button>
        <button
          type="button"
          class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer border disabled:opacity-40"
          style="border-color: var(--gk-border); color: var(--gk-text);"
          :disabled="!hasAnyInput"
          @click="copyUnifiedPatch"
        >
          复制 Diff
        </button>
        <button
          type="button"
          class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer border disabled:opacity-40"
          style="border-color: var(--gk-border); color: var(--gk-muted);"
          :disabled="!hasAnyInput"
          @click="clearAll"
        >
          清空
        </button>
      </div>
    </div>

    <!-- JSON Parse Warning Banner (if jsonSortMode enabled with invalid JSON) -->
    <div
      v-if="jsonModeWarning"
      class="px-4 py-1.5 text-xs border-b shrink-0"
      style="background: rgba(245,158,11,0.14); border-color: var(--gk-divider); color: var(--gk-amber);"
    >
      ⚠ {{ jsonModeWarning }}（已自动回退为纯文本对比）
    </div>

    <!-- Collapsible Split Input Editors -->
    <div
      v-show="!inputsCollapsed"
      class="h-[34%] min-h-[150px] max-h-[300px] grid grid-cols-2 border-b shrink-0 overflow-hidden"
      style="border-color: var(--gk-border);"
    >
      <!-- Left Input -->
      <div class="flex flex-col min-h-0 border-r" style="border-color: var(--gk-divider);">
        <div
          class="px-3 py-1.5 border-b flex items-center justify-between text-xs shrink-0"
          style="background: var(--gk-toolbar); border-color: var(--gk-divider);"
        >
          <span class="font-medium flex items-center gap-2" style="color: var(--gk-text);">
            <span>原始文本 / JSON (A)</span>
            <span
              v-if="leftInput.trim()"
              class="px-1.5 py-0.2 rounded text-[10px]"
              :style="
                leftJsonCheck.ok
                  ? 'background: rgba(63,185,80,0.16); color: #3fb950;'
                  : 'background: var(--gk-inset); color: var(--gk-dim);'
              "
            >
              {{ leftJsonCheck.ok ? 'JSON ✓' : 'TEXT' }}
            </span>
          </span>
          <div class="flex items-center gap-2">
            <button
              type="button"
              class="hover:underline cursor-pointer"
              style="color: var(--gk-teal);"
              @click="pasteToSide('left')"
            >
              粘贴
            </button>
            <button
              v-if="leftInput"
              type="button"
              class="hover:underline cursor-pointer"
              style="color: var(--gk-muted);"
              @click="leftInput = ''"
            >
              清空
            </button>
          </div>
        </div>
        <textarea
          v-model="leftInput"
          placeholder="在此粘贴左侧原始文本、配置或接口返回 JSON..."
          spellcheck="false"
          class="flex-1 w-full p-3 font-mono-code text-xs leading-5 focus:outline-none resize-none"
          style="background: var(--gk-inset); color: var(--gk-text);"
        />
      </div>

      <!-- Right Input -->
      <div class="flex flex-col min-h-0">
        <div
          class="px-3 py-1.5 border-b flex items-center justify-between text-xs shrink-0"
          style="background: var(--gk-toolbar); border-color: var(--gk-divider);"
        >
          <span class="font-medium flex items-center gap-2" style="color: var(--gk-text);">
            <span>目标文本 / JSON (B)</span>
            <span
              v-if="rightInput.trim()"
              class="px-1.5 py-0.2 rounded text-[10px]"
              :style="
                rightJsonCheck.ok
                  ? 'background: rgba(63,185,80,0.16); color: #3fb950;'
                  : 'background: var(--gk-inset); color: var(--gk-dim);'
              "
            >
              {{ rightJsonCheck.ok ? 'JSON ✓' : 'TEXT' }}
            </span>
          </span>
          <div class="flex items-center gap-2">
            <button
              type="button"
              class="hover:underline cursor-pointer"
              style="color: var(--gk-teal);"
              @click="pasteToSide('right')"
            >
              粘贴
            </button>
            <button
              v-if="rightInput"
              type="button"
              class="hover:underline cursor-pointer"
              style="color: var(--gk-muted);"
              @click="rightInput = ''"
            >
              清空
            </button>
          </div>
        </div>
        <textarea
          v-model="rightInput"
          placeholder="在此粘贴右侧目标文本、配置或接口返回 JSON..."
          spellcheck="false"
          class="flex-1 w-full p-3 font-mono-code text-xs leading-5 focus:outline-none resize-none"
          style="background: var(--gk-inset); color: var(--gk-text);"
        />
      </div>
    </div>

    <!-- Diff Summary & Navigation Strip -->
    <div
      class="px-4 py-1.5 border-b flex flex-wrap items-center justify-between gap-2 text-xs shrink-0"
      style="background: var(--gk-left); border-color: var(--gk-divider);"
    >
      <div class="flex items-center gap-2.5">
        <span class="font-medium" style="color: var(--gk-text);">并排差异视图</span>
        <template v-if="hasAnyInput">
          <span
            v-if="diffResult.identical"
            class="px-2 py-0.5 rounded font-semibold"
            style="background: rgba(63, 185, 80, 0.18); color: #3fb950;"
          >
            ✓ 两侧内容完全一致（共 {{ diffResult.stats.equal }} 行）
          </span>
          <span v-else class="flex items-center gap-2 font-mono-code">
            <span style="color: var(--gk-amber);">~{{ diffResult.stats.modify }} 修改</span>
            <span style="color: #3fb950;">+{{ diffResult.stats.insert }} 新增</span>
            <span style="color: var(--gk-red);">-{{ diffResult.stats.delete }} 删除</span>
            <span style="color: var(--gk-dim);">={{ diffResult.stats.equal }} 相同</span>
          </span>
        </template>
      </div>

      <div v-if="diffResult.changeIndices.length > 0" class="flex items-center gap-1.5">
        <span class="font-mono-code text-[11px]" style="color: var(--gk-muted);">
          共 {{ diffResult.changeIndices.length }} 处差异块
        </span>
        <button
          type="button"
          class="px-2 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer border"
          style="border-color: var(--gk-border); color: var(--gk-text);"
          @click="jumpToHunk(-1)"
        >
          ↑ 上一处
        </button>
        <button
          type="button"
          class="px-2 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer border"
          style="border-color: var(--gk-border); color: var(--gk-text);"
          @click="jumpToHunk(1)"
        >
          ↓ 下一处
        </button>
      </div>
    </div>

    <!-- Side-by-Side Diff Viewer -->
    <div ref="diffScrollRef" class="flex-1 min-h-0 overflow-auto font-mono-code text-xs leading-6 select-text">
      <div
        v-if="!hasAnyInput"
        class="h-full flex flex-col items-center justify-center text-center space-y-2 text-xs select-none"
        style="color: var(--gk-dim);"
      >
        <div class="text-sm font-medium" style="color: var(--gk-muted);">在上方粘贴两段文本或 JSON 即可实时对比</div>
        <div>开启「JSON 语义排序对比」可忽略键顺序与缩进格式差异，直接高亮真实字段变化</div>
      </div>

      <div v-else class="min-w-[680px]">
        <template v-for="item in displayItems" :key="item.type === 'gap' ? item.id : `r-${item.row.index}`">
          <!-- Collapsed Equal Rows Gap -->
          <button
            v-if="item.type === 'gap'"
            type="button"
            class="w-full py-1 px-4 text-center text-[11px] border-y cursor-pointer hover:bg-[var(--gk-hover)] transition-colors select-none"
            style="background: var(--gk-left); border-color: var(--gk-divider); color: var(--gk-teal);"
            @click="expandedGaps[item.id] = true"
          >
            ··· 展开已折叠的 {{ item.hiddenCount }} 行相同内容 ···
          </button>

          <!-- Diff Row -->
          <div
            v-else
            :data-diff-row="item.row.index"
            class="grid grid-cols-2 border-b"
            style="border-color: rgba(255,255,255,0.03);"
          >
            <!-- Left Cell -->
            <div
              class="flex min-w-0 border-r"
              :style="{
                borderColor: 'var(--gk-divider)',
                background:
                  item.row.kind === 'delete' || item.row.kind === 'modify'
                    ? 'rgba(229, 83, 75, 0.13)'
                    : item.row.kind === 'insert'
                      ? 'rgba(255, 255, 255, 0.02)'
                      : 'transparent'
              }"
            >
              <span
                class="w-11 px-2 text-right shrink-0 select-none border-r"
                :style="{
                  borderColor: 'var(--gk-divider)',
                  color:
                    item.row.kind === 'delete' || item.row.kind === 'modify'
                      ? '#ff9b95'
                      : 'var(--gk-dim)'
                }"
              >
                {{ item.row.leftLineNo ?? '' }}
              </span>
              <span class="w-4 text-center shrink-0 select-none" style="color: #ff9b95;">
                {{ item.row.kind === 'delete' || item.row.kind === 'modify' ? '-' : '' }}
              </span>
              <div class="flex-1 min-w-0 pr-3 whitespace-pre-wrap break-all" style="color: var(--gk-text);">
                <template v-if="item.row.kind === 'modify' && item.row.leftSegments">
                  <span
                    v-for="(seg, si) in item.row.leftSegments"
                    :key="si"
                    :style="seg.changed ? 'background: rgba(229, 83, 75, 0.42); border-radius: 2px;' : ''"
                  >{{ seg.text }}</span>
                </template>
                <template v-else>{{ item.row.leftText }}</template>
              </div>
            </div>

            <!-- Right Cell -->
            <div
              class="flex min-w-0"
              :style="{
                background:
                  item.row.kind === 'insert' || item.row.kind === 'modify'
                    ? 'rgba(56, 161, 105, 0.14)'
                    : item.row.kind === 'delete'
                      ? 'rgba(255, 255, 255, 0.02)'
                      : 'transparent'
              }"
            >
              <span
                class="w-11 px-2 text-right shrink-0 select-none border-r"
                :style="{
                  borderColor: 'var(--gk-divider)',
                  color:
                    item.row.kind === 'insert' || item.row.kind === 'modify'
                      ? '#86efac'
                      : 'var(--gk-dim)'
                }"
              >
                {{ item.row.rightLineNo ?? '' }}
              </span>
              <span class="w-4 text-center shrink-0 select-none" style="color: #86efac;">
                {{ item.row.kind === 'insert' || item.row.kind === 'modify' ? '+' : '' }}
              </span>
              <div class="flex-1 min-w-0 pr-3 whitespace-pre-wrap break-all" style="color: var(--gk-text);">
                <template v-if="item.row.kind === 'modify' && item.row.rightSegments">
                  <span
                    v-for="(seg, si) in item.row.rightSegments"
                    :key="si"
                    :style="seg.changed ? 'background: rgba(56, 161, 105, 0.42); border-radius: 2px;' : ''"
                  >{{ seg.text }}</span>
                </template>
                <template v-else>{{ item.row.rightText }}</template>
              </div>
            </div>
          </div>
        </template>
      </div>
    </div>
  </section>
</template>
