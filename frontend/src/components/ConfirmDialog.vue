<script setup lang="ts">
import { onBeforeUnmount, onMounted } from 'vue'

const props = defineProps<{
  open: boolean
  title: string
  message: string
  confirmLabel?: string
  cancelLabel?: string
  danger?: boolean
}>()

const emit = defineEmits<{
  (e: 'confirm'): void
  (e: 'cancel'): void
}>()

function onKeydown(e: KeyboardEvent) {
  if (!props.open) return
  if (e.key === 'Escape') {
    e.preventDefault()
    e.stopPropagation()
    emit('cancel')
  }
}

onMounted(() => {
  window.addEventListener('keydown', onKeydown, true)
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown, true)
})
</script>

<template>
  <div
    v-if="open"
    class="fixed inset-0 z-50 flex items-center justify-center p-4"
    style="background: rgba(0, 0, 0, 0.55); backdrop-filter: blur(3px);"
    @click.self="emit('cancel')"
  >
    <div
      class="w-full max-w-md rounded-xl border shadow-2xl p-4 space-y-3"
      style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
    >
      <div class="text-base font-semibold">{{ title }}</div>
      <div class="text-[13.5px] leading-6 whitespace-pre-wrap" style="color: var(--gk-muted);">{{ message }}</div>
      <div class="flex justify-end gap-2 pt-1">
        <button
          type="button"
          class="px-3.5 py-1.5 rounded text-[13px] hover:bg-[var(--gk-hover)] cursor-pointer"
          style="border: 1px solid var(--gk-border); color: var(--gk-text);"
          @click="emit('cancel')"
        >
          {{ cancelLabel || '取消' }}
        </button>
        <button
          type="button"
          class="px-3.5 py-1.5 rounded text-[13px] font-semibold cursor-pointer"
          :style="{
            background: danger ? 'var(--gk-red)' : 'var(--gk-blue)',
            color: '#ffffff'
          }"
          @click="emit('confirm')"
        >
          {{ confirmLabel || '确认执行' }}
        </button>
      </div>
    </div>
  </div>
</template>
