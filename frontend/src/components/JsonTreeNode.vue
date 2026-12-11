<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import ChevronIcon from './ChevronIcon.vue'

defineOptions({ name: 'JsonTreeNode' })

const props = withDefaults(
  defineProps<{
    name?: string | number
    value: unknown
    depth?: number
    expandSignal?: number
    collapseSignal?: number
    isLast?: boolean
  }>(),
  {
    depth: 0,
    expandSignal: 0,
    collapseSignal: 0,
    isLast: true
  }
)

const emit = defineEmits<{
  (e: 'copyValue', text: string): void
}>()

const isArray = computed(() => Array.isArray(props.value))
const isObject = computed(() => props.value !== null && typeof props.value === 'object' && !Array.isArray(props.value))
const isExpandable = computed(() => isArray.value || isObject.value)

const entries = computed<Array<{ key: string | number; val: unknown }>>(() => {
  if (isArray.value) {
    return (props.value as unknown[]).map((val, idx) => ({ key: idx, val }))
  }
  if (isObject.value) {
    return Object.entries(props.value as Record<string, unknown>).map(([key, val]) => ({ key, val }))
  }
  return []
})

const expanded = ref(props.depth < 3)

watch(
  () => props.expandSignal,
  (n, prev) => {
    if (n !== prev && n > 0) expanded.value = true
  }
)

watch(
  () => props.collapseSignal,
  (n, prev) => {
    if (n !== prev && n > 0) expanded.value = props.depth === 0
  }
)

const primitiveMeta = computed(() => {
  const v = props.value
  if (v === null) return { text: 'null', color: 'var(--gk-dim)', italic: true }
  if (typeof v === 'string') return { text: JSON.stringify(v), color: 'var(--gk-green)', italic: false }
  if (typeof v === 'number') return { text: String(v), color: 'var(--gk-amber)', italic: false }
  if (typeof v === 'boolean') return { text: String(v), color: '#a855f7', italic: false }
  return { text: String(v), color: 'var(--gk-text)', italic: false }
})

function copyCurrent() {
  const raw = typeof props.value === 'string' ? props.value : JSON.stringify(props.value, null, 2)
  emit('copyValue', raw)
}
</script>

<template>
  <div class="font-mono-code leading-6" :style="{ fontSize: 'var(--code-font)' }">
    <!-- Expandable Object / Array -->
    <template v-if="isExpandable">
      <div
        class="group flex items-center gap-1 rounded px-1 -mx-1 hover:bg-[var(--gk-hover)] cursor-pointer select-none"
        @click="expanded = !expanded"
      >
        <ChevronIcon :expanded="expanded" size="sm" style="color: var(--gk-muted);" />
        <template v-if="name !== undefined">
          <span v-if="typeof name === 'string'" style="color: var(--gk-teal);">"{{ name }}"</span>
          <span v-else style="color: var(--gk-dim);">{{ name }}</span>
          <span style="color: var(--gk-muted);">:</span>
        </template>

        <span style="color: var(--gk-muted);">{{ isArray ? '[' : '{' }}</span>
        <template v-if="!expanded">
          <span
            class="px-1.5 rounded text-[11px]"
            style="background: var(--gk-toolbar); color: var(--gk-dim);"
          >
            {{ entries.length }} {{ isArray ? '项' : '键' }}
          </span>
          <span style="color: var(--gk-muted);">{{ isArray ? ']' : '}' }}{{ isLast ? '' : ',' }}</span>
        </template>
        <span v-else-if="entries.length === 0" style="color: var(--gk-muted);">
          {{ isArray ? ']' : '}' }}{{ isLast ? '' : ',' }}
        </span>

        <button
          type="button"
          class="ml-auto px-1.5 py-0.5 rounded text-[10.5px] opacity-0 group-hover:opacity-100 hover:bg-[var(--gk-toolbar)] cursor-pointer"
          style="color: var(--gk-muted);"
          title="复制此节点 JSON"
          @click.stop="copyCurrent"
        >
          复制
        </button>
      </div>

      <div
        v-if="expanded && entries.length > 0"
        class="pl-4 ml-1.5 border-l"
        style="border-color: var(--gk-divider);"
      >
        <JsonTreeNode
          v-for="(item, idx) in entries"
          :key="`${String(item.key)}-${idx}`"
          :name="item.key"
          :value="item.val"
          :depth="depth + 1"
          :expand-signal="expandSignal"
          :collapse-signal="collapseSignal"
          :is-last="idx === entries.length - 1"
          @copy-value="emit('copyValue', $event)"
        />
      </div>

      <div v-if="expanded && entries.length > 0" class="pl-4" style="color: var(--gk-muted);">
        {{ isArray ? ']' : '}' }}{{ isLast ? '' : ',' }}
      </div>
    </template>

    <!-- Primitive Value -->
    <div
      v-else
      class="group flex items-baseline gap-1 pl-4 rounded px-1 -mx-1 hover:bg-[var(--gk-hover)]"
    >
      <template v-if="name !== undefined">
        <span v-if="typeof name === 'string'" class="shrink-0" style="color: var(--gk-teal);">"{{ name }}"</span>
        <span v-else class="shrink-0" style="color: var(--gk-dim);">{{ name }}</span>
        <span class="shrink-0" style="color: var(--gk-muted);">:</span>
      </template>

      <span
        class="break-all select-text"
        :class="primitiveMeta.italic ? 'italic' : ''"
        :style="{ color: primitiveMeta.color }"
      >{{ primitiveMeta.text }}</span>
      <span v-if="!isLast" style="color: var(--gk-muted);">,</span>

      <button
        type="button"
        class="ml-auto px-1.5 py-0.5 rounded text-[10.5px] opacity-0 group-hover:opacity-100 hover:bg-[var(--gk-toolbar)] cursor-pointer shrink-0"
        style="color: var(--gk-muted);"
        title="复制此值"
        @click.stop="copyCurrent"
      >
        复制
      </button>
    </div>
  </div>
</template>
