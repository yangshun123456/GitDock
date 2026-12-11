<script setup lang="ts">
defineProps<{
  checked: boolean
  indeterminate?: boolean
  disabled?: boolean
  title?: string
}>()

const emit = defineEmits<{
  (e: 'toggle'): void
}>()
</script>

<template>
  <button
    type="button"
    role="checkbox"
    :aria-checked="indeterminate ? 'mixed' : checked"
    :disabled="disabled"
    :title="title"
    class="w-[17px] h-[17px] rounded-[4px] shrink-0 inline-flex items-center justify-center transition-colors cursor-pointer disabled:opacity-35 disabled:cursor-not-allowed"
    :style="{
      background: checked || indeterminate ? 'var(--gk-blue)' : 'transparent',
      border: `1.5px solid ${checked || indeterminate ? 'var(--gk-blue)' : 'var(--gk-dim)'}`
    }"
    @click.stop="emit('toggle')"
  >
    <svg
      v-if="indeterminate"
      class="w-3 h-3"
      viewBox="0 0 12 12"
      fill="none"
      stroke="#ffffff"
      stroke-width="2"
      stroke-linecap="round"
    >
      <path d="M2.5 6h7" />
    </svg>
    <svg
      v-else-if="checked"
      class="w-3 h-3"
      viewBox="0 0 12 12"
      fill="none"
      stroke="#ffffff"
      stroke-width="2"
      stroke-linecap="round"
      stroke-linejoin="round"
    >
      <path d="M2.4 6.2L4.9 8.7L9.6 3.4" />
    </svg>
  </button>
</template>
