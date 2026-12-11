<script setup lang="ts">
withDefaults(
  defineProps<{
    size?: 'sm' | 'md'
  }>(),
  {
    size: 'sm'
  }
)
</script>

<template>
  <svg
    :class="size === 'md' ? 'w-4 h-4' : 'w-3.5 h-3.5'"
    class="shrink-0 inline-block"
    viewBox="0 0 24 24"
    fill="currentColor"
    fill-opacity="0.16"
    stroke="currentColor"
    stroke-width="2.1"
    stroke-linecap="round"
    stroke-linejoin="round"
    aria-hidden="true"
  >
    <path d="M17.5 19H9a5 5 0 1 1 .9-9.9A6 6 0 0 1 21 11.5a4.5 4.5 0 0 1-3.5 7.5Z" />
  </svg>
</template>
