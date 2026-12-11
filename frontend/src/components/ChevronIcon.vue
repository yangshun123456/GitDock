<script setup lang="ts">
defineProps<{
  expanded?: boolean
  size?: 'sm' | 'md'
}>()
</script>

<template>
  <svg
    class="shrink-0 transition-transform duration-150"
    :class="[
      size === 'sm' ? 'w-3.5 h-3.5' : 'w-4 h-4',
      expanded ? 'rotate-90' : ''
    ]"
    viewBox="0 0 16 16"
    fill="none"
    stroke="currentColor"
    stroke-width="1.9"
    stroke-linecap="round"
    stroke-linejoin="round"
  >
    <path d="M6 3.75L10.25 8L6 12.25" />
  </svg>
</template>
